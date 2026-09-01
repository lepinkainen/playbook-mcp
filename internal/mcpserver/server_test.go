package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lepinkainen/llm-shared-mcp/internal/catalog"
)

const fixtureRoot = "../catalog/testdata/fixture"

// connect builds a catalog over the shared test fixture, wraps it in an MCP
// server, and connects a client to it over an in-memory transport. It
// returns the connected client session; the caller should Close it (or rely
// on t.Cleanup via defer at the call site).
func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()

	c, err := catalog.New(fixtureRoot)
	if err != nil {
		t.Fatalf("catalog.New(%q) failed: %v", fixtureRoot, err)
	}

	srv := New(c, "test", false)

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0.0.1"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	ctx := context.Background()
	if _, err := srv.Connect(ctx, serverTransport, nil); err != nil {
		t.Fatalf("server.Connect failed: %v", err)
	}
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client.Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// connectWritable is connect's writable counterpart: it copies the shared
// fixture into a scratch directory first, since the add_guidance tests
// under it write to disk and must never touch the checked-in fixture. It
// returns the scratch root alongside the session so tests can assert
// nothing was written outside it.
func connectWritable(t *testing.T) (*mcp.ClientSession, string) {
	t.Helper()

	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(fixtureRoot)); err != nil {
		t.Fatalf("CopyFS(%q) failed: %v", fixtureRoot, err)
	}

	c, err := catalog.New(dir)
	if err != nil {
		t.Fatalf("catalog.New(%q) failed: %v", dir, err)
	}

	srv := New(c, "test", true)

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0.0.1"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	ctx := context.Background()
	if _, err := srv.Connect(ctx, serverTransport, nil); err != nil {
		t.Fatalf("server.Connect failed: %v", err)
	}
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client.Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, dir
}

// connectWritableElicit is connectWritable's variant that also attaches a
// client-side elicitation handler, so add_guidance's confirm-before-write
// gate can be exercised end to end (accept, decline, and — via connectWritable
// itself, which sets no handler and so declares no elicitation capability —
// the no-capability-proceeds case).
//
// The server rejects the client's SEP-2575 "server/discover" probe with
// CodeUnsupportedProtocolVersion, exactly as in the SDK's own
// TestInMemory_E2E_DiscoverFallback_UnsupportedProtocolVersion. That forces
// mcp.NewClient's default Connect to fall back to the legacy "initialize"
// handshake, which negotiates protocol version 2025-11-25 — the version
// under which ServerSession.Elicit is still a synchronous RPC, matching how
// most real-world MCP clients negotiate today. Answering discover truthfully
// instead (e.g. by only trimming the advertised version list) doesn't work:
// the SDK's built-in discover handler unconditionally records session state
// as a side effect of merely being called, which then makes the client's
// subsequent legacy initialize fail as a "duplicate initialize" — so the
// probe must be intercepted before that handler runs at all.
func connectWritableElicit(t *testing.T, handler func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error)) (*mcp.ClientSession, string) {
	t.Helper()

	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(fixtureRoot)); err != nil {
		t.Fatalf("CopyFS(%q) failed: %v", fixtureRoot, err)
	}

	c, err := catalog.New(dir)
	if err != nil {
		t.Fatalf("catalog.New(%q) failed: %v", dir, err)
	}

	srv := New(c, "test", true)
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "server/discover" {
				return nil, &jsonrpc.Error{Code: mcp.CodeUnsupportedProtocolVersion, Message: "unsupported protocol version"}
			}
			return next(ctx, method, req)
		}
	})

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: handler,
	})
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	ctx := context.Background()
	if _, err := srv.Connect(ctx, serverTransport, nil); err != nil {
		t.Fatalf("server.Connect failed: %v", err)
	}
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client.Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, dir
}

func callToolJSON(t *testing.T, session *mcp.ClientSession, name string, args map[string]any, out any) {
	t.Helper()
	ctx := context.Background()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%q) failed: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("CallTool(%q) returned an error result: %+v", name, res.Content)
	}
	if len(res.Content) == 0 {
		t.Fatalf("CallTool(%q) returned no content", name)
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("CallTool(%q) content[0] is not TextContent: %T", name, res.Content[0])
	}
	if err := json.Unmarshal([]byte(text.Text), out); err != nil {
		t.Fatalf("CallTool(%q) failed to unmarshal result JSON: %v\nraw: %s", name, err, text.Text)
	}
}

func TestListTools(t *testing.T) {
	session := connect(t)
	ctx := context.Background()

	res, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	// Exactly 5: the read-only set below, with add_guidance gated out
	// because connect(t) builds a non-writable server (New(..., false)).
	if len(res.Tools) != 5 {
		names := make([]string, 0, len(res.Tools))
		for _, tool := range res.Tools {
			names = append(names, tool.Name)
		}
		t.Fatalf("ListTools returned %d tools, want 5: %v", len(res.Tools), names)
	}

	want := map[string]bool{
		"list_guidelines":   true,
		"get_guideline":     true,
		"search_guidelines": true,
		"list_templates":    true,
		"get_template":      true,
	}
	for _, tool := range res.Tools {
		if !want[tool.Name] {
			t.Errorf("unexpected tool %q", tool.Name)
		}
		delete(want, tool.Name)
	}
	if len(want) != 0 {
		t.Errorf("missing tools: %v", want)
	}
}

func TestListTools_WriteEnabled(t *testing.T) {
	session, _ := connectWritable(t)
	ctx := context.Background()

	res, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(res.Tools) != 6 {
		names := make([]string, 0, len(res.Tools))
		for _, tool := range res.Tools {
			names = append(names, tool.Name)
		}
		t.Fatalf("ListTools returned %d tools, want 6: %v", len(res.Tools), names)
	}

	found := false
	for _, tool := range res.Tools {
		if tool.Name == "add_guidance" {
			found = true
		}
	}
	if !found {
		t.Error("writable server's ListTools did not include add_guidance")
	}
}

func TestListGuidelinesTool(t *testing.T) {
	session := connect(t)

	var out ListGuidelinesOut
	callToolJSON(t, session, "list_guidelines", map[string]any{"scope": "go"}, &out)

	found := false
	for _, g := range out.Guidelines {
		if g.ID == "languages/go.md" {
			found = true
			if g.ApproxTokens <= 0 {
				t.Errorf("ApproxTokens = %d, want > 0", g.ApproxTokens)
			}
		}
	}
	if !found {
		t.Fatalf("list_guidelines(scope=go) did not include languages/go.md: %+v", out.Guidelines)
	}

	tplFound := false
	for _, tpl := range out.Templates {
		if tpl.ID == "templates/golangci.yml" {
			tplFound = true
			if tpl.DestHint != ".golangci.yml" {
				t.Errorf("DestHint = %q, want .golangci.yml", tpl.DestHint)
			}
		}
	}
	if !tplFound {
		t.Fatalf("list_guidelines(scope=go) did not include templates/golangci.yml: %+v", out.Templates)
	}
}

func TestListGuidelinesTool_NoTemplatesForScope(t *testing.T) {
	session := connect(t)

	var out ListGuidelinesOut
	callToolJSON(t, session, "list_guidelines", map[string]any{"scope": "python"}, &out)

	if out.Templates == nil {
		t.Error("Templates is nil, want a non-nil empty slice")
	}
	if len(out.Templates) != 0 {
		t.Errorf("Templates = %+v, want none for scope=python", out.Templates)
	}
}

func TestGetGuidelineTool(t *testing.T) {
	session := connect(t)

	var out GetGuidelineOut
	callToolJSON(t, session, "get_guideline", map[string]any{"id": "languages/go.md"}, &out)
	if out.Title != "Go Fixture Guidelines" {
		t.Errorf("Title = %q, want %q", out.Title, "Go Fixture Guidelines")
	}
	if out.Content == "" {
		t.Error("Content is empty, want full document text")
	}

	tplFound := false
	for _, tpl := range out.ReferencedTemplates {
		if tpl.ID == "templates/golangci.yml" {
			tplFound = true
			if tpl.DestHint != ".golangci.yml" {
				t.Errorf("DestHint = %q, want .golangci.yml", tpl.DestHint)
			}
		}
	}
	if !tplFound {
		t.Fatalf("get_guideline(languages/go.md) ReferencedTemplates missing templates/golangci.yml: %+v", out.ReferencedTemplates)
	}

	var sectionOut GetGuidelineOut
	callToolJSON(t, session, "get_guideline", map[string]any{"id": "languages/go.md", "section": "libraries"}, &sectionOut)
	if sectionOut.Content == "" {
		t.Error("section Content is empty")
	}
}

func TestGetGuidelineTool_NoReferencedTemplates(t *testing.T) {
	session := connect(t)

	var out GetGuidelineOut
	callToolJSON(t, session, "get_guideline", map[string]any{"id": "docker.md"}, &out)

	if out.ReferencedTemplates == nil {
		t.Error("ReferencedTemplates is nil, want a non-nil empty slice")
	}
	if len(out.ReferencedTemplates) != 0 {
		t.Errorf("ReferencedTemplates = %+v, want none for docker.md", out.ReferencedTemplates)
	}
}

func TestGetGuidelineTool_UnknownID(t *testing.T) {
	session := connect(t)
	ctx := context.Background()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_guideline",
		Arguments: map[string]any{"id": "does/not/exist.md"},
	})
	if err != nil {
		t.Fatalf("CallTool failed transport-level: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected an error result for an unknown guideline id")
	}
}

func TestSearchGuidelinesTool(t *testing.T) {
	session := connect(t)

	var out SearchGuidelinesOut
	callToolJSON(t, session, "search_guidelines", map[string]any{"query": "sqlite"}, &out)
	if len(out.Hits) == 0 {
		t.Fatal("search_guidelines(query=sqlite) returned no hits")
	}
}

func TestListTemplatesTool(t *testing.T) {
	session := connect(t)

	var out ListTemplatesOut
	callToolJSON(t, session, "list_templates", map[string]any{"language": "go"}, &out)

	found := false
	for _, tpl := range out.Templates {
		if tpl.ID == "templates/golangci.yml" {
			found = true
			if tpl.DestHint != ".golangci.yml" {
				t.Errorf("DestHint = %q, want .golangci.yml", tpl.DestHint)
			}
		}
	}
	if !found {
		t.Fatalf("list_templates(language=go) did not include templates/golangci.yml: %+v", out.Templates)
	}
}

func TestGetTemplateTool(t *testing.T) {
	session := connect(t)

	var out GetTemplateOut
	callToolJSON(t, session, "get_template", map[string]any{"id": "templates/golangci.yml"}, &out)
	if out.Content == "" {
		t.Error("Content is empty, want template file text")
	}
	if out.DestHint != ".golangci.yml" {
		t.Errorf("DestHint = %q, want .golangci.yml", out.DestHint)
	}
}

func TestResources(t *testing.T) {
	session := connect(t)
	ctx := context.Background()

	listRes, err := session.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("ListResources failed: %v", err)
	}
	if len(listRes.Resources) == 0 {
		t.Fatal("ListResources returned no resources")
	}

	const knownURI = "llm-shared://README.md"
	readRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: knownURI})
	if err != nil {
		t.Fatalf("ReadResource(%q) failed: %v", knownURI, err)
	}
	if len(readRes.Contents) == 0 || readRes.Contents[0].Text == "" {
		t.Fatalf("ReadResource(%q) returned no text content", knownURI)
	}
	if readRes.Contents[0].MIMEType != "text/markdown" {
		t.Errorf("MIMEType = %q, want text/markdown", readRes.Contents[0].MIMEType)
	}

	const bogusURI = "llm-shared://does/not/exist.md"
	if _, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: bogusURI}); err == nil {
		t.Fatalf("ReadResource(%q) unexpectedly succeeded", bogusURI)
	}
}

// listFiles returns every regular file under root, relative to root and
// sorted, for before/after comparisons that prove a rejected write touched
// nothing.
func listFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir(%q) failed: %v", root, err)
	}
	sort.Strings(files)
	return files
}

// TestAddGuidanceTool also covers confirmAppend's no-elicitation-capability
// path: connectWritable's client sets no ElicitationHandler, so it declares
// no elicitation capability at initialize, and the write must proceed
// without a confirmation round trip.
func TestAddGuidanceTool(t *testing.T) {
	session, _ := connectWritable(t)

	var addOut AddGuidanceOut
	callToolJSON(t, session, "add_guidance", map[string]any{
		"id":      "languages/go.md",
		"content": "Never use panic for expected error paths.",
	}, &addOut)

	if addOut.ID != "languages/go.md" {
		t.Errorf("ID = %q, want %q", addOut.ID, "languages/go.md")
	}
	if addOut.Path == "" {
		t.Error("Path is empty, want the absolute path written")
	}

	// End-to-end proof of the catalog.AppendTo re-parse fix: get_guideline
	// in the same session must see the new text without a restart.
	var getOut GetGuidelineOut
	callToolJSON(t, session, "get_guideline", map[string]any{"id": "languages/go.md"}, &getOut)
	if !strings.Contains(getOut.Content, "Never use panic for expected error paths.") {
		t.Fatalf("get_guideline after add_guidance does not contain the appended text: %q", getOut.Content)
	}
}

func TestAddGuidanceTool_Section(t *testing.T) {
	session, _ := connectWritable(t)

	var addOut AddGuidanceOut
	callToolJSON(t, session, "add_guidance", map[string]any{
		"id":      "languages/go.md",
		"section": "libraries",
		"content": "Also consider golang.org/x/sync for errgroup.",
	}, &addOut)

	if addOut.Section != "Libraries" {
		t.Errorf("Section = %q, want resolved heading %q", addOut.Section, "Libraries")
	}

	var sectionOut GetGuidelineOut
	callToolJSON(t, session, "get_guideline", map[string]any{"id": "languages/go.md", "section": "libraries"}, &sectionOut)
	if !strings.Contains(sectionOut.Content, "Also consider golang.org/x/sync for errgroup.") {
		t.Fatalf("Libraries section does not contain the appended text: %q", sectionOut.Content)
	}
}

func TestAddGuidanceTool_ElicitationAccept(t *testing.T) {
	session, dir := connectWritableElicit(t, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		if !strings.Contains(req.Params.Message, "languages/go.md") {
			t.Errorf("elicitation message = %q, want it to name the target document", req.Params.Message)
		}
		if !strings.Contains(req.Params.Message, "Never use panic for expected error paths.") {
			t.Errorf("elicitation message = %q, want it to contain the exact text to append", req.Params.Message)
		}
		return &mcp.ElicitResult{Action: "accept"}, nil
	})

	var addOut AddGuidanceOut
	callToolJSON(t, session, "add_guidance", map[string]any{
		"id":      "languages/go.md",
		"content": "Never use panic for expected error paths.",
	}, &addOut)

	data, err := os.ReadFile(filepath.Join(dir, "languages/go.md"))
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if !strings.Contains(string(data), "Never use panic for expected error paths.") {
		t.Fatalf("file on disk does not contain the appended text after an accepted elicitation: %q", data)
	}
}

func TestAddGuidanceTool_ElicitationDecline(t *testing.T) {
	session, dir := connectWritableElicit(t, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "decline"}, nil
	})
	ctx := context.Background()

	path := filepath.Join(dir, "languages/go.md")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "add_guidance",
		Arguments: map[string]any{"id": "languages/go.md", "content": "Never use panic for expected error paths."},
	})
	if err != nil {
		t.Fatalf("CallTool failed transport-level: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected an error result when the user declines the elicitation")
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if string(before) != string(after) {
		t.Fatalf("file changed after a declined elicitation:\nbefore: %q\nafter:  %q", before, after)
	}
}

// A client can advertise elicitation and still be unable to serve the
// request — most importantly on a session negotiated at protocol version
// 2026-07-28 or later, where SEP-2322 forbids server-initiated elicitation
// outright. That is the "elicitation unavailable" case, not a refusal, so
// the write proceeds and the host's own tool-approval prompt is the gate.
// Without this fallback add_guidance would be dead on any such client.
func TestAddGuidanceTool_ElicitationUnavailableFallsBack(t *testing.T) {
	session, dir := connectWritableElicit(t, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return nil, fmt.Errorf("elicitation/create cannot be sent on this protocol version")
	})

	var addOut AddGuidanceOut
	callToolJSON(t, session, "add_guidance", map[string]any{
		"id":      "languages/go.md",
		"content": "Never use panic for expected error paths.",
	}, &addOut)

	data, err := os.ReadFile(filepath.Join(dir, "languages/go.md"))
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if !strings.Contains(string(data), "Never use panic for expected error paths.") {
		t.Fatalf("write did not proceed when elicitation was unavailable: %q", data)
	}
}

func TestAddGuidanceTool_RejectsTemplate(t *testing.T) {
	session, _ := connectWritable(t)
	ctx := context.Background()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "add_guidance",
		Arguments: map[string]any{"id": "templates/golangci.yml", "content": "some text"},
	})
	if err != nil {
		t.Fatalf("CallTool failed transport-level: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected an error result for a template id")
	}
}

func TestAddGuidanceTool_RejectsTraversal(t *testing.T) {
	session, dir := connectWritable(t)
	ctx := context.Background()

	before := listFiles(t, dir)

	for _, id := range []string{"../../etc/passwd", "README.md/../../x", ".git/config"} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      "add_guidance",
			Arguments: map[string]any{"id": id, "content": "some text"},
		})
		if err != nil {
			t.Fatalf("CallTool(%q) failed transport-level: %v", id, err)
		}
		if !res.IsError {
			t.Errorf("expected an error result for traversal id %q", id)
		}
	}

	after := listFiles(t, dir)
	if !equalStringSlices(before, after) {
		t.Fatalf("traversal attempts changed the file tree:\nbefore: %v\nafter:  %v", before, after)
	}
}

func TestAddGuidanceTool_RejectsH1(t *testing.T) {
	session, _ := connectWritable(t)
	ctx := context.Background()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "add_guidance",
		Arguments: map[string]any{"id": "languages/go.md", "content": "# A Second Title"},
	})
	if err != nil {
		t.Fatalf("CallTool failed transport-level: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected an error result for content starting with a top-level heading")
	}
}

func TestAddGuidanceTool_RejectsOversize(t *testing.T) {
	session, _ := connectWritable(t)
	ctx := context.Background()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "add_guidance",
		Arguments: map[string]any{"id": "languages/go.md", "content": strings.Repeat("a", 8<<10+1)},
	})
	if err != nil {
		t.Fatalf("CallTool failed transport-level: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected an error result for oversize content")
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestOutputSchemasHaveNoNullableTypes guards the schema-portability fix in
// outputSchemaFor. The jsonschema generator marks every Go slice as
// ["null","array"], which is legal JSON Schema but is refused or silently
// dropped by several MCP clients. The walk is generic over marshalled JSON
// rather than over the Go structs, so it keeps working as the output types
// change.
func TestOutputSchemasHaveNoNullableTypes(t *testing.T) {
	session, _ := connectWritable(t)

	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(res.Tools) == 0 {
		t.Fatal("ListTools returned no tools")
	}

	for _, tool := range res.Tools {
		if tool.OutputSchema == nil {
			t.Errorf("tool %q has no output schema", tool.Name)
			continue
		}
		raw, err := json.Marshal(tool.OutputSchema)
		if err != nil {
			t.Fatalf("marshalling %q output schema: %v", tool.Name, err)
		}
		var node any
		if err := json.Unmarshal(raw, &node); err != nil {
			t.Fatalf("unmarshalling %q output schema: %v", tool.Name, err)
		}
		for _, path := range nullableTypePaths(node, tool.Name) {
			t.Errorf("%s: \"type\" is an array containing \"null\"; several MCP clients "+
				"reject or drop such a tool. Schema: %s", path, raw)
		}
	}
}

// nullableTypePaths returns the dotted paths of every object in node whose
// "type" is an array containing "null".
func nullableTypePaths(node any, path string) []string {
	var bad []string
	switch n := node.(type) {
	case map[string]any:
		if types, ok := n["type"].([]any); ok {
			for _, ty := range types {
				if ty == "null" {
					bad = append(bad, path+".type")
					break
				}
			}
		}
		keys := make([]string, 0, len(n))
		for k := range n {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			bad = append(bad, nullableTypePaths(n[k], path+"."+k)...)
		}
	case []any:
		for i, v := range n {
			bad = append(bad, nullableTypePaths(v, fmt.Sprintf("%s[%d]", path, i))...)
		}
	}
	return bad
}
