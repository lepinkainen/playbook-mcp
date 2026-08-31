package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lepinkainen/llm-shared-mcp/internal/catalog"
	"github.com/lepinkainen/llm-shared-mcp/internal/search"
)

// --- list_guidelines ---

// ListGuidelinesIn is the input to the list_guidelines tool.
type ListGuidelinesIn struct {
	Scope string `json:"scope,omitempty" jsonschema:"Filter to one scope: generic, go, python, javascript, swift, or swiftui. Omit or pass 'all' to list every guideline."`
}

// GuidelineInfo summarizes one guideline document for list_guidelines.
type GuidelineInfo struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Summary      string   `json:"summary"`
	Scopes       []string `json:"scopes"`
	Sections     []string `json:"sections"`
	ApproxTokens int      `json:"approx_tokens"`
}

// ListGuidelinesOut is the output of the list_guidelines tool.
type ListGuidelinesOut struct {
	Guidelines []GuidelineInfo `json:"guidelines"`
}

func registerListGuidelines(s *mcp.Server, c *catalog.Catalog, reg *resourceRegistry, h mcp.ResourceHandler) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "list_guidelines",
		Description: "List the development guideline documents available for this workspace: universal " +
			"practices (git, project management, GitHub issues, shell tooling with rg/fd, Docker/GHCR " +
			"patterns) plus per-language conventions for Go (preferred libraries, golangci-lint config, " +
			"Taskfile, GitHub Actions CI), Python, JavaScript/TypeScript, Swift, and SwiftUI. Filter with " +
			"`scope`. Each result reports `approx_tokens` — the cost of fetching the whole document with " +
			"get_guideline — and its section names; for a large document, pass one of those section names " +
			"to get_guideline's `section` parameter instead of fetching the whole file.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in ListGuidelinesIn) (*mcp.CallToolResult, ListGuidelinesOut, error) {
		syncResources(s, c, reg, h)

		entries := c.List(in.Scope)
		out := make([]GuidelineInfo, 0, len(entries))
		for _, e := range entries {
			out = append(out, GuidelineInfo{
				ID:           e.ID,
				Title:        e.Title,
				Summary:      e.Summary,
				Scopes:       e.Scopes,
				Sections:     sectionNames(e),
				ApproxTokens: e.ApproxTokens,
			})
		}
		return nil, ListGuidelinesOut{Guidelines: out}, nil
	})
}

// --- get_guideline ---

// GetGuidelineIn is the input to the get_guideline tool.
type GetGuidelineIn struct {
	ID      string `json:"id" jsonschema:"The guideline id from list_guidelines, e.g. 'languages/go.md' or 'docker.md'."`
	Section string `json:"section,omitempty" jsonschema:"Optional H2 section name (case-insensitive prefix match, e.g. 'GitHub Container Registry') to fetch only that part instead of the whole document."`
}

// GetGuidelineOut is the output of the get_guideline tool.
type GetGuidelineOut struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Section string `json:"section,omitempty"`
	Content string `json:"content"`
}

func registerGetGuideline(s *mcp.Server, c *catalog.Catalog, reg *resourceRegistry, h mcp.ResourceHandler) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "get_guideline",
		Description: "Fetch the full text of one guideline document by id, or just one of its sections. " +
			"Returns the whole document when `section` is omitted — never truncated silently. Use " +
			"list_guidelines first to find valid ids and, for large documents, section names. `section` " +
			"is matched case-insensitively against the section heading, by prefix or by any distinctive " +
			"word in it, so 'GoReleaser' reaches a section titled 'Releasing with GoReleaser'.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in GetGuidelineIn) (*mcp.CallToolResult, GetGuidelineOut, error) {
		syncResources(s, c, reg, h)

		entry, ok := c.Get(in.ID)
		if !ok || entry.Kind != "guideline" {
			return nil, GetGuidelineOut{}, fmt.Errorf(
				"unknown guideline id %q; valid ids: %s", in.ID, strings.Join(guidelineIDs(c), ", "))
		}

		if in.Section == "" {
			content, _ := c.Content(in.ID)
			return nil, GetGuidelineOut{ID: entry.ID, Title: entry.Title, Content: content}, nil
		}

		name, content, ok := c.SectionContent(in.ID, in.Section)
		if !ok {
			return nil, GetGuidelineOut{}, fmt.Errorf(
				"unknown section %q in %q; valid sections: %s", in.Section, in.ID, strings.Join(sectionNames(entry), ", "))
		}
		return nil, GetGuidelineOut{ID: entry.ID, Title: entry.Title, Section: name, Content: content}, nil
	})
}

// --- search_guidelines ---

// SearchGuidelinesIn is the input to the search_guidelines tool.
type SearchGuidelinesIn struct {
	Query string `json:"query" jsonschema:"Whitespace-separated search terms, matched case-insensitively against headings and body text across all guidelines and templates."`
	Scope string `json:"scope,omitempty" jsonschema:"Restrict results to one scope: generic, go, python, javascript, swift, or swiftui. Omit or 'all' to search everything."`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum number of hits to return (default 10, max 50)."`
}

// SearchGuidelinesOut is the output of the search_guidelines tool.
type SearchGuidelinesOut struct {
	Hits []search.Hit `json:"hits"`
}

func registerSearchGuidelines(s *mcp.Server, c *catalog.Catalog, reg *resourceRegistry, h mcp.ResourceHandler) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "search_guidelines",
		Description: "Search across every guideline and template for a keyword or phrase, e.g. 'sqlite', " +
			"'golangci', 'gitignore', or 'GHCR tagging'. Faster than reading whole documents when you need " +
			"one specific rule or convention. Results are ranked and include the enclosing section and a " +
			"snippet; use get_guideline or get_template to fetch the full document a hit came from.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in SearchGuidelinesIn) (*mcp.CallToolResult, SearchGuidelinesOut, error) {
		syncResources(s, c, reg, h)
		hits := search.Search(c, in.Query, in.Scope, in.Limit)
		return nil, SearchGuidelinesOut{Hits: hits}, nil
	})
}

// --- list_templates ---

// ListTemplatesIn is the input to the list_templates tool.
type ListTemplatesIn struct {
	Language string `json:"language,omitempty" jsonschema:"Filter to one scope: generic, go, python, javascript, swift, or swiftui. Omit or pass 'all' to list every template."`
}

// TemplateInfo summarizes one template file for list_templates.
type TemplateInfo struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Summary  string   `json:"summary"`
	Scopes   []string `json:"scopes"`
	DestHint string   `json:"dest_hint,omitempty"`
}

// ListTemplatesOut is the output of the list_templates tool.
type ListTemplatesOut struct {
	Templates []TemplateInfo `json:"templates"`
}

func registerListTemplates(s *mcp.Server, c *catalog.Catalog, reg *resourceRegistry, h mcp.ResourceHandler) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "list_templates",
		Description: "List ready-to-copy starter files and config templates for this workspace: a " +
			"Taskfile.yml (build/test/lint task runner), golangci-lint v2 config, Dockerfiles (pure-Go and " +
			"CGO variants) and docker-compose, GitHub Actions CI/release workflows and a GHCR " +
			"build-and-push workflow, Dependabot config, and language-specific .gitignore files for Go, " +
			"Python, and JavaScript. Filter with `language`. Each result's `dest_hint` says where the file " +
			"belongs in a consuming project, e.g. '.golangci.yml' or '.github/workflows/ci.yml'.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in ListTemplatesIn) (*mcp.CallToolResult, ListTemplatesOut, error) {
		syncResources(s, c, reg, h)

		entries := c.Templates(in.Language)
		out := make([]TemplateInfo, 0, len(entries))
		for _, e := range entries {
			out = append(out, TemplateInfo{
				ID:       e.ID,
				Title:    e.Title,
				Summary:  e.Summary,
				Scopes:   e.Scopes,
				DestHint: e.DestHint,
			})
		}
		return nil, ListTemplatesOut{Templates: out}, nil
	})
}

// --- get_template ---

// GetTemplateIn is the input to the get_template tool.
type GetTemplateIn struct {
	ID string `json:"id" jsonschema:"The template id from list_templates, e.g. 'templates/golangci.yml'."`
}

// GetTemplateOut is the output of the get_template tool.
type GetTemplateOut struct {
	ID       string `json:"id"`
	DestHint string `json:"dest_hint,omitempty"`
	Content  string `json:"content"`
}

func registerGetTemplate(s *mcp.Server, c *catalog.Catalog, reg *resourceRegistry, h mcp.ResourceHandler) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_template",
		Description: "Fetch the full content of one template file by id, ready to write to `dest_hint` in a consuming project. Use list_templates first to find valid ids.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in GetTemplateIn) (*mcp.CallToolResult, GetTemplateOut, error) {
		syncResources(s, c, reg, h)

		entry, ok := c.Get(in.ID)
		if !ok || entry.Kind != "template" {
			return nil, GetTemplateOut{}, fmt.Errorf(
				"unknown template id %q; valid ids: %s", in.ID, strings.Join(templateIDs(c), ", "))
		}

		content, _ := c.Content(in.ID)
		return nil, GetTemplateOut{ID: entry.ID, DestHint: entry.DestHint, Content: content}, nil
	})
}
