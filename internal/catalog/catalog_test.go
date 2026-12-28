package catalog

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

const fixtureRoot = "testdata/fixture"

func mustCatalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := New(fixtureRoot)
	if err != nil {
		t.Fatalf("New(%q) failed: %v", fixtureRoot, err)
	}
	return c
}

func TestNew_InvalidRoot(t *testing.T) {
	if _, err := New("testdata/does-not-exist"); err == nil {
		t.Fatal("expected error for missing root, got nil")
	}
	if _, err := New("testdata/fixture/README.md"); err == nil {
		t.Fatal("expected error for non-directory root, got nil")
	}
}

func TestClassification(t *testing.T) {
	c := mustCatalog(t)

	tests := []struct {
		id         string
		wantFound  bool
		wantKind   string
		wantScopes []string
		wantDest   string
	}{
		{id: "README.md", wantFound: true, wantKind: "guideline", wantScopes: []string{"generic"}},
		{id: "docker.md", wantFound: true, wantKind: "guideline", wantScopes: []string{"generic", "go"}},
		{id: "languages/go.md", wantFound: true, wantKind: "guideline", wantScopes: []string{"go"}},
		{id: "languages/python.md", wantFound: true, wantKind: "guideline", wantScopes: []string{"python"}},
		{id: "utils/README.md", wantFound: true, wantKind: "guideline", wantScopes: []string{"generic"}},
		{id: "templates/golangci.yml", wantFound: true, wantKind: "template", wantScopes: []string{"go"}, wantDest: ".golangci.yml"},
		{id: "templates/gitignore-go", wantFound: true, wantKind: "template", wantScopes: []string{"go"}, wantDest: ".gitignore"},
		{id: "templates/Taskfile.yml", wantFound: true, wantKind: "template", wantScopes: []string{"generic"}, wantDest: "Taskfile.yml"},
		// Swift scope, and deliberately no dest hint — it lives beside the
		// Swift sources, whose directory differs per project.
		{id: "templates/airbnb.swiftformat", wantFound: true, wantKind: "template", wantScopes: []string{"swift"}, wantDest: ""},
		{id: "scripts/setup.sh", wantFound: true, wantKind: "template", wantScopes: []string{"generic"}},
		{id: "create-gh-labels.sh", wantFound: true, wantKind: "template", wantScopes: []string{"generic"}},

		// Must NOT be indexed at all.
		{id: "LICENSE", wantFound: false},
		{id: "utils/tool.go", wantFound: false},
		{id: ".claude/hidden.md", wantFound: false},
	}

	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			e, ok := c.Get(tt.id)
			if ok != tt.wantFound {
				t.Fatalf("Get(%q) found=%v, want %v", tt.id, ok, tt.wantFound)
			}
			if !tt.wantFound {
				return
			}
			if e.Kind != tt.wantKind {
				t.Errorf("Kind = %q, want %q", e.Kind, tt.wantKind)
			}
			if !equalStrings(e.Scopes, tt.wantScopes) {
				t.Errorf("Scopes = %v, want %v", e.Scopes, tt.wantScopes)
			}
			if tt.wantDest != "" && e.DestHint != tt.wantDest {
				t.Errorf("DestHint = %q, want %q", e.DestHint, tt.wantDest)
			}
		})
	}
}

func TestTitleAndSummaryExtraction(t *testing.T) {
	c := mustCatalog(t)

	e, ok := c.Get("languages/go.md")
	if !ok {
		t.Fatal("languages/go.md not found")
	}
	if e.Title != "Go Fixture Guidelines" {
		t.Errorf("Title = %q, want %q", e.Title, "Go Fixture Guidelines")
	}
	if e.Summary != "Prefer the standard library where possible." {
		t.Errorf("Summary = %q, want %q", e.Summary, "Prefer the standard library where possible.")
	}

	// python.md has no prose paragraph at all, only a list: the first list
	// item should be used as a fallback summary.
	py, ok := c.Get("languages/python.md")
	if !ok {
		t.Fatal("languages/python.md not found")
	}
	if py.Summary != "Use uv for dependency management." {
		t.Errorf("Summary = %q, want list-item fallback %q", py.Summary, "Use uv for dependency management.")
	}

	// Non-markdown template: title falls back to the base filename.
	tf, ok := c.Get("templates/Taskfile.yml")
	if !ok {
		t.Fatal("templates/Taskfile.yml not found")
	}
	if tf.Title != "Taskfile.yml" {
		t.Errorf("Title = %q, want base filename %q", tf.Title, "Taskfile.yml")
	}
	if tf.Sections != nil {
		t.Errorf("Sections = %v, want nil for non-markdown file", tf.Sections)
	}
}

func TestSectionsSkipFencedHeadings(t *testing.T) {
	c := mustCatalog(t)

	e, ok := c.Get("fenced.md")
	if !ok {
		t.Fatal("fenced.md not found")
	}
	if len(e.Sections) != 2 {
		t.Fatalf("got %d sections, want 2: %+v", len(e.Sections), e.Sections)
	}
	if e.Sections[0].Name != "Real Section One" {
		t.Errorf("Sections[0].Name = %q, want %q", e.Sections[0].Name, "Real Section One")
	}
	if e.Sections[1].Name != "Real Section Two" {
		t.Errorf("Sections[1].Name = %q, want %q", e.Sections[1].Name, "Real Section Two")
	}
	for _, s := range e.Sections {
		if s.Name == "Also not a heading" {
			t.Fatalf("fenced '## ' comment was incorrectly parsed as a section: %+v", s)
		}
	}
}

func TestSectionContent(t *testing.T) {
	c := mustCatalog(t)

	name, content, ok := c.SectionContent("fenced.md", "real section one")
	if !ok {
		t.Fatal("SectionContent for 'real section one' not found")
	}
	if name != "Real Section One" {
		t.Errorf("matched section name = %q, want %q", name, "Real Section One")
	}
	if want := "## Real Section One"; content[:len(want)] != want {
		t.Errorf("SectionContent should start with the heading line, got %q", content)
	}

	if _, _, ok := c.SectionContent("fenced.md", "does not exist"); ok {
		t.Fatal("SectionContent for a bogus section unexpectedly succeeded")
	}
}

// A section may be requested by a distinctive word from the middle of its
// heading, not only by its opening words.
func TestSectionContentSubstringFallback(t *testing.T) {
	c := mustCatalog(t)

	name, content, ok := c.SectionContent("fenced.md", "section one")
	if !ok {
		t.Fatal("substring match for 'section one' not found")
	}
	if name != "Real Section One" {
		t.Errorf("matched section name = %q, want %q", name, "Real Section One")
	}
	if want := "## Real Section One"; content[:len(want)] != want {
		t.Errorf("content should start with the heading line, got %q", content)
	}
}

func TestListAndTemplatesScopeFilter(t *testing.T) {
	c := mustCatalog(t)

	all := c.List("")
	if len(all) == 0 {
		t.Fatal("List(\"\") returned no guidelines")
	}
	for _, e := range all {
		if e.Kind != "guideline" {
			t.Errorf("List returned non-guideline entry %q", e.ID)
		}
	}

	goGuidelines := c.List("go")
	found := false
	for _, e := range goGuidelines {
		if e.ID != "languages/go.md" && !slices.Contains(e.Scopes, "go") {
			t.Errorf("List(\"go\") returned entry %q without go scope: %v", e.ID, e.Scopes)
		}
		if e.ID == "languages/go.md" {
			found = true
		}
	}
	if !found {
		t.Error("List(\"go\") did not include languages/go.md")
	}

	goTemplates := c.Templates("go")
	for _, e := range goTemplates {
		if e.Kind != "template" {
			t.Errorf("Templates returned non-template entry %q", e.ID)
		}
	}
}

func TestAllSortedByID(t *testing.T) {
	c := mustCatalog(t)
	all := c.All()
	if !sort.SliceIsSorted(all, func(i, j int) bool { return all[i].ID < all[j].ID }) {
		t.Fatal("All() is not sorted by ID")
	}
}

func TestRefresh_MtimeInvalidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.md")

	if err := os.WriteFile(path, []byte("# Doc\n\nOriginal content.\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	c, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	content, ok := c.Content("doc.md")
	if !ok || content == "" {
		t.Fatalf("Content(doc.md) = %q, %v", content, ok)
	}
	if e, _ := c.Get("doc.md"); e.Summary != "Original content." {
		t.Fatalf("Summary = %q, want %q", e.Summary, "Original content.")
	}

	// Ensure the mtime actually advances even on filesystems with coarse
	// mtime resolution.
	future := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(path, []byte("# Doc\n\nUpdated content.\n"), 0o644); err != nil {
		t.Fatalf("rewrite WriteFile: %v", err)
	}
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	if err := c.Refresh(); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	e, ok := c.Get("doc.md")
	if !ok {
		t.Fatal("doc.md missing after refresh")
	}
	if e.Summary != "Updated content." {
		t.Fatalf("Summary after refresh = %q, want %q", e.Summary, "Updated content.")
	}
}

// mustWritableCatalog copies the fixture into a scratch directory so
// AppendTo tests can write to disk without touching the checked-in fixture.
func mustWritableCatalog(t *testing.T) *Catalog {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(fixtureRoot)); err != nil {
		t.Fatalf("CopyFS(%q) failed: %v", fixtureRoot, err)
	}
	c, err := New(dir)
	if err != nil {
		t.Fatalf("New(%q) failed: %v", dir, err)
	}
	return c
}

func TestAppendTo_EndOfFile(t *testing.T) {
	c := mustWritableCatalog(t)

	name, absPath, err := c.AppendTo("languages/go.md", "", "Never use panic for expected error paths.")
	if err != nil {
		t.Fatalf("AppendTo failed: %v", err)
	}
	if name != "" {
		t.Errorf("name = %q, want empty for an EOF append", name)
	}

	onDisk, err := os.ReadFile(absPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) failed: %v", absPath, err)
	}
	if !strings.HasSuffix(strings.TrimRight(string(onDisk), "\n"), "Never use panic for expected error paths.") {
		t.Errorf("on-disk content does not end with the appended text: %q", onDisk)
	}

	content, ok := c.Content("languages/go.md")
	if !ok {
		t.Fatal("Content(languages/go.md) not found after AppendTo")
	}
	if content != string(onDisk) {
		t.Errorf("Content() = %q, want the on-disk content %q", content, onDisk)
	}
}

func TestAppendTo_Section(t *testing.T) {
	c := mustWritableCatalog(t)

	before, ok := c.Get("README.md")
	if !ok {
		t.Fatal("README.md not found")
	}
	var usageBefore Section
	for _, s := range before.Sections {
		if s.Name == "Usage" {
			usageBefore = s
		}
	}
	if usageBefore.Name == "" {
		t.Fatal("fixture README.md has no Usage section")
	}

	name, _, err := c.AppendTo("README.md", "overview", "Extra overview text.")
	if err != nil {
		t.Fatalf("AppendTo failed: %v", err)
	}
	if name != "Overview" {
		t.Errorf("name = %q, want %q", name, "Overview")
	}

	sectionName, sectionContent, ok := c.SectionContent("README.md", "overview")
	if !ok {
		t.Fatal("SectionContent(overview) not found after AppendTo")
	}
	if sectionName != "Overview" {
		t.Errorf("SectionContent name = %q, want %q", sectionName, "Overview")
	}
	if !strings.Contains(sectionContent, "Extra overview text.") {
		t.Errorf("Overview section does not contain the appended text: %q", sectionContent)
	}
	if strings.Contains(sectionContent, "## Usage") {
		t.Errorf("appended text leaked into the next section's heading: %q", sectionContent)
	}

	// The blank line separating the section from the next heading must
	// survive the append: without it the appended prose abuts "## Usage".
	full, _ := c.Content("README.md")
	if !strings.Contains(full, "Extra overview text.\n\n## Usage") {
		t.Errorf("appended text is not separated from the next heading by a blank line:\n%s", full)
	}

	after, ok := c.Get("README.md")
	if !ok {
		t.Fatal("README.md not found after AppendTo")
	}
	var usageAfter Section
	for _, s := range after.Sections {
		if s.Name == "Usage" {
			usageAfter = s
		}
	}
	if usageAfter.Name == "" {
		t.Fatal("Usage section missing after AppendTo re-parse")
	}
	if usageAfter.Line <= usageBefore.Line {
		t.Errorf("Usage.Line = %d, want it to have shifted later than the original %d", usageAfter.Line, usageBefore.Line)
	}
}

func TestAppendTo_NewSectionAtEOF(t *testing.T) {
	c := mustWritableCatalog(t)

	_, _, err := c.AppendTo("languages/go.md", "", "## New Section\n\nSome new guidance.")
	if err != nil {
		t.Fatalf("AppendTo failed: %v", err)
	}

	e, ok := c.Get("languages/go.md")
	if !ok {
		t.Fatal("languages/go.md not found after AppendTo")
	}
	found := false
	for _, s := range e.Sections {
		if s.Name == "New Section" {
			found = true
		}
	}
	if !found {
		t.Errorf("Sections after AppendTo do not include the new section: %+v", e.Sections)
	}
}

// TestAppendTo_SameSizeSameSecond is the regression guard for the trap
// described on AppendTo: it must re-parse inline rather than lean on
// Refresh's mtime/size invalidation, which would go stale within one mtime
// tick when two writes land at the same size.
func TestAppendTo_SameSizeSameSecond(t *testing.T) {
	c := mustWritableCatalog(t)

	if _, _, err := c.AppendTo("languages/go.md", "", "AAA"); err != nil {
		t.Fatalf("first AppendTo failed: %v", err)
	}
	if _, _, err := c.AppendTo("languages/go.md", "", "BBB"); err != nil {
		t.Fatalf("second AppendTo failed: %v", err)
	}

	content, ok := c.Content("languages/go.md")
	if !ok {
		t.Fatal("Content(languages/go.md) not found")
	}
	if !strings.Contains(content, "AAA") {
		t.Errorf("content missing first append %q: %q", "AAA", content)
	}
	if !strings.Contains(content, "BBB") {
		t.Errorf("content missing second append %q: %q", "BBB", content)
	}
}

func TestAppendTo_UnknownID(t *testing.T) {
	c := mustWritableCatalog(t)
	if _, _, err := c.AppendTo("does/not/exist.md", "", "text"); err == nil {
		t.Fatal("expected an error for an unknown id")
	}
}

func TestAppendTo_UnknownSection(t *testing.T) {
	c := mustWritableCatalog(t)
	if _, _, err := c.AppendTo("languages/go.md", "does not exist", "text"); err == nil {
		t.Fatal("expected an error for an unknown section")
	}
}

func equalStrings(a, b []string) bool {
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
