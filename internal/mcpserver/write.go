package mcpserver

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lepinkainen/llm-shared-mcp/internal/catalog"
)

// --- add_guidance ---

// maxContentBytes bounds a single add_guidance call. There is no writer
// rate limit or per-client quota: YAGNI behind a bearer token on a
// single-user server.
const maxContentBytes = 8 << 10

// AddGuidanceIn is the input to the add_guidance tool.
type AddGuidanceIn struct {
	ID      string `json:"id" jsonschema:"The guideline id from list_guidelines, e.g. 'languages/go.md' or 'docker.md'. Must already exist; add_guidance cannot create a new document."`
	Section string `json:"section,omitempty" jsonschema:"Optional H2 section name (case-insensitive prefix match) to append within. Omit to append at the end of the document; content starting with '## Heading' then lands as a new section."`
	Content string `json:"content" jsonschema:"Text to append, written in the document's existing voice: terse prose, not a changelog entry. Max 8KB. Must not start with a top-level '# ' heading."`
}

// AddGuidanceOut is the output of the add_guidance tool.
type AddGuidanceOut struct {
	ID      string `json:"id"`
	Section string `json:"section,omitempty"` // resolved heading as written
	Path    string `json:"path"`              // absolute path written, so the caller can commit it
}

func registerAddGuidance(s *mcp.Server, c *catalog.Catalog, reg *resourceRegistry, h mcp.ResourceHandler) {
	nonDestructive := false
	mcp.AddTool(s, &mcp.Tool{
		Name: "add_guidance",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Append Guidance to Shared Repo",
			ReadOnlyHint:    false,
			DestructiveHint: &nonDestructive, // appends only; never overwrites or deletes existing text
			IdempotentHint:  false,           // calling twice with the same args appends twice
		},
		Description: "Append guidance to an existing guideline document. This edits the shared " +
			"llm-shared repository used by every project that reads through this server, so it may only " +
			"be called after the user has explicitly approved this specific addition — never on your own " +
			"judgment. Search with list_guidelines, get_guideline, or search_guidelines first, and don't " +
			"duplicate a rule that's already there. Write terse prose in the document's existing voice, " +
			"not a changelog entry. The server does not commit or push; it only writes the file and " +
			"returns the absolute path, and the caller is responsible for committing it.",
		OutputSchema: outputSchemaFor[AddGuidanceOut](),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in AddGuidanceIn) (*mcp.CallToolResult, AddGuidanceOut, error) {
		syncResources(s, c, reg, h)

		// Membership in the catalog under Kind == "guideline" is the whole
		// validation: walk() only ever produces ids that shouldIndex
		// accepted, so this single lookup simultaneously rejects path
		// traversal, absolute paths, symlink escapes, writes outside the
		// root, non-markdown, .git/ internals, templates, and scripts.
		entry, ok := c.Get(in.ID)
		if !ok || entry.Kind != "guideline" || !strings.HasSuffix(in.ID, ".md") {
			return nil, AddGuidanceOut{}, fmt.Errorf(
				"unknown guideline id %q; valid ids: %s", in.ID, strings.Join(guidelineIDs(c), ", "))
		}

		content := strings.ReplaceAll(in.Content, "\r\n", "\n")
		trimmed := strings.TrimSpace(content)
		switch {
		case trimmed == "":
			return nil, AddGuidanceOut{}, fmt.Errorf("content is empty")
		case len(content) > maxContentBytes:
			return nil, AddGuidanceOut{}, fmt.Errorf("content is %d bytes, want <= %d", len(content), maxContentBytes)
		case !utf8.ValidString(content):
			return nil, AddGuidanceOut{}, fmt.Errorf("content is not valid UTF-8")
		case strings.HasPrefix(trimmed, "# "):
			return nil, AddGuidanceOut{}, fmt.Errorf("content must not start with a top-level '# ' heading; use '## ' for a new section")
		}

		sectionName := ""
		if in.Section != "" {
			name, _, ok := c.SectionContent(in.ID, in.Section)
			if !ok {
				return nil, AddGuidanceOut{}, fmt.Errorf(
					"unknown section %q in %q; valid sections: %s", in.Section, in.ID, strings.Join(sectionNames(entry), ", "))
			}
			sectionName = name
		}

		if err := confirmAppend(ctx, req, in.ID, sectionName, content); err != nil {
			return nil, AddGuidanceOut{}, err
		}

		name, path, err := c.AppendTo(in.ID, in.Section, content)
		if err != nil {
			return nil, AddGuidanceOut{}, fmt.Errorf("add_guidance: %w", err)
		}

		return nil, AddGuidanceOut{ID: in.ID, Section: name, Path: path}, nil
	})
}

// confirmAppend asks the connected client's user to approve the exact text
// about to be appended, via MCP elicitation. When the client didn't declare
// elicitation support at initialize time, it is skipped entirely and the
// caller relies on the host's own MCP tool-approval prompt instead. Returns
// nil only when the write should proceed: either the user accepted, or no
// elicitation capability was offered.
func confirmAppend(ctx context.Context, req *mcp.CallToolRequest, id, section, content string) error {
	caps := req.Session.InitializeParams().Capabilities
	if caps == nil || caps.Elicitation == nil {
		return nil
	}

	where := fmt.Sprintf("%q (end of document)", id)
	if section != "" {
		where = fmt.Sprintf("%q, section %q", id, section)
	}
	msg := fmt.Sprintf("Append the following text to %s in the shared llm-shared repository:\n\n%s", where, content)

	res, err := req.Session.Elicit(ctx, &mcp.ElicitParams{Message: msg})
	if err != nil {
		// The client advertised elicitation but the request could not be
		// made — most likely a session negotiated at protocol version
		// 2026-07-28 or later, where SEP-2322 forbids server-initiated
		// elicitation outright. That is the "elicitation unavailable" case,
		// not a refusal, so fall back to the host's own tool-approval
		// prompt rather than making the tool unusable.
		slog.Warn("mcpserver: elicitation unavailable, falling back to the host's approval prompt",
			"tool", "add_guidance", "error", err)
		return nil
	}
	if res.Action != "accept" {
		return fmt.Errorf("add_guidance: user did not approve the write (%s)", res.Action)
	}
	return nil
}
