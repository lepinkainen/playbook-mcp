package mcpserver

import (
	"context"
	"fmt"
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
	mcp.AddTool(s, &mcp.Tool{
		Name: "add_guidance",
		Description: "Append guidance to an existing guideline document. This edits the shared " +
			"llm-shared repository used by every project that reads through this server: search with " +
			"list_guidelines, get_guideline, or search_guidelines first, and don't duplicate a rule " +
			"that's already there. Write terse prose in the document's existing voice, not a changelog " +
			"entry. The server does not commit or push; it only writes the file and returns the absolute " +
			"path, and the caller is responsible for committing it.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in AddGuidanceIn) (*mcp.CallToolResult, AddGuidanceOut, error) {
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

		if in.Section != "" {
			if _, _, ok := c.SectionContent(in.ID, in.Section); !ok {
				return nil, AddGuidanceOut{}, fmt.Errorf(
					"unknown section %q in %q; valid sections: %s", in.Section, in.ID, strings.Join(sectionNames(entry), ", "))
			}
		}

		name, path, err := c.AppendTo(in.ID, in.Section, content)
		if err != nil {
			return nil, AddGuidanceOut{}, fmt.Errorf("add_guidance: %w", err)
		}

		return nil, AddGuidanceOut{ID: in.ID, Section: name, Path: path}, nil
	})
}
