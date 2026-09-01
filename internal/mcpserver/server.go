// Package mcpserver wires up the playbook MCP server: five tools for
// browsing and searching guidelines/templates, an optional sixth tool to
// write guidance back, plus one MCP resource per catalog entry.
package mcpserver

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lepinkainen/playbook-mcp/internal/catalog"
)

const resourceURIPrefix = "playbook://"

const instructions = `Shared development conventions, coding guidelines, and file templates for ` +
	`this workspace: preferred libraries and build/lint/CI setup for Go, Python, JavaScript, and ` +
	`Swift/SwiftUI, Docker/GHCR patterns, shell tooling, and GitHub issue workflow. Call ` +
	`list_guidelines before writing code, scaffolding a project, configuring CI or linting, or ` +
	`choosing a library — and just as much when auditing, checking, or reviewing an existing project ` +
	`against these conventions, where its templates double as a conformance checklist. Prefer these ` +
	`conventions over language or tool defaults, but treat them as a living guide, not a spec: if a ` +
	`project does something differently and its way is better, say so in your reply and explain why, ` +
	`rather than silently conforming the project to the guide. Use search_guidelines to find a ` +
	`specific rule, and list_templates / get_template to fetch or check config files against.`

const writableInstructions = ` add_guidance can append to an existing guideline document (it never ` +
	`creates new files), and only once the user has explicitly approved that specific text — never call ` +
	`it on your own judgment. The caller, not the server, is responsible for committing the change.`

// New builds an MCP server exposing the catalog's guidelines and templates
// as tools and resources. version is reported in the server's
// Implementation metadata. writable gates registration of the add_guidance
// tool: when false the tool is never registered, so a read-only deployment
// stays read-only by construction rather than by a runtime check inside a
// live handler.
func New(c *catalog.Catalog, version string, writable bool) *mcp.Server {
	instr := instructions
	if writable {
		instr += writableInstructions
	}

	s := mcp.NewServer(&mcp.Implementation{
		Name:    "playbook",
		Title:   "Playbook — Shared Development Conventions",
		Version: version,
	}, &mcp.ServerOptions{
		Instructions: instr,
	})

	reg := &resourceRegistry{}
	resHandler := makeResourceHandler(c)

	registerListGuidelines(s, c, reg, resHandler)
	registerGetGuideline(s, c, reg, resHandler)
	registerSearchGuidelines(s, c, reg, resHandler)
	registerListTemplates(s, c, reg, resHandler)
	registerGetTemplate(s, c, reg, resHandler)
	if writable {
		registerAddGuidance(s, c, reg, resHandler)
	}

	// Populate the initial resource list so a client's first ListResources
	// call (before any tool has run) already reflects the catalog.
	syncResources(s, c, reg, resHandler)

	return s
}

// resourceRegistry tracks which resource URIs are currently registered on
// the mcp.Server, so syncResources can diff against the catalog and only
// add/remove what changed.
type resourceRegistry struct {
	mu      sync.Mutex
	current map[string]bool
}

// syncResources refreshes the catalog and reconciles the server's
// registered resources against it: removing resources for entries that
// disappeared, and adding resources for entries that are new. It never
// updates an already-registered resource, so after an add_guidance append
// that resource's advertised Size/Title/Description is stale until restart;
// ReadResource re-reads live content regardless, so this is cosmetic.
func syncResources(s *mcp.Server, c *catalog.Catalog, reg *resourceRegistry, handler mcp.ResourceHandler) {
	if err := c.Refresh(); err != nil {
		slog.Error("mcpserver: catalog refresh failed", "error", err)
	}

	reg.mu.Lock()
	defer reg.mu.Unlock()
	if reg.current == nil {
		reg.current = make(map[string]bool)
	}

	entries := c.All()
	want := make(map[string]*catalog.Entry, len(entries))
	for _, e := range entries {
		want[resourceURIPrefix+e.ID] = e
	}

	var toRemove []string
	for uri := range reg.current {
		if _, ok := want[uri]; !ok {
			toRemove = append(toRemove, uri)
		}
	}
	if len(toRemove) > 0 {
		s.RemoveResources(toRemove...)
		for _, uri := range toRemove {
			delete(reg.current, uri)
		}
	}

	for uri, e := range want {
		if reg.current[uri] {
			continue
		}
		content, _ := c.Content(e.ID)
		s.AddResource(&mcp.Resource{
			URI:         uri,
			Name:        e.ID,
			Title:       e.Title,
			Description: e.Summary,
			MIMEType:    mimeType(e.ID),
			Size:        int64(len(content)),
		}, handler)
		reg.current[uri] = true
	}
}

func makeResourceHandler(c *catalog.Catalog) mcp.ResourceHandler {
	return func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		uri := req.Params.URI
		id := strings.TrimPrefix(uri, resourceURIPrefix)

		if err := c.Refresh(); err != nil {
			slog.Error("mcpserver: catalog refresh failed", "error", err)
		}

		content, ok := c.Content(id)
		if !ok {
			return nil, mcp.ResourceNotFoundError(uri)
		}

		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{
				{URI: uri, MIMEType: mimeType(id), Text: content},
			},
		}, nil
	}
}

func mimeType(id string) string {
	if strings.HasSuffix(id, ".md") {
		return "text/markdown"
	}
	return "text/plain"
}

func guidelineIDs(c *catalog.Catalog) []string {
	entries := c.List("all")
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	sort.Strings(ids)
	return ids
}

func templateIDs(c *catalog.Catalog) []string {
	entries := c.Templates("all")
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	sort.Strings(ids)
	return ids
}

func sectionNames(e *catalog.Entry) []string {
	names := make([]string, 0, len(e.Sections))
	for _, s := range e.Sections {
		names = append(names, s.Name)
	}
	return names
}

// outputSchemaFor builds the JSON Schema for a tool's output type, with
// every ["null","array"] type union rewritten to a plain "array". The
// generator marks Go slices nullable because a nil slice marshals to null,
// but several MCP clients read "type" as a single string and either reject
// the tool or drop the constraint. Every handler in this package builds its
// slices with make(...) and never returns nil, so "array" is both more
// portable and more accurate.
func outputSchemaFor[T any]() *jsonschema.Schema {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Errorf("outputSchemaFor[%T]: %w", *new(T), err))
	}
	collapseNullable(s)
	return s
}

// collapseNullable walks s recursively (through Items, Properties, and
// AdditionalProperties) and rewrites every ["null", X] type union to the
// plain type X.
func collapseNullable(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if len(s.Types) == 2 && s.Types[0] == "null" {
		s.Type, s.Types = s.Types[1], nil
	}
	collapseNullable(s.Items)
	collapseNullable(s.AdditionalProperties)
	for _, p := range s.Properties {
		collapseNullable(p)
	}
}
