package search

import (
	"testing"

	"github.com/lepinkainen/llm-shared-mcp/internal/catalog"
)

const fixtureRoot = "../catalog/testdata/fixture"

func mustCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	c, err := catalog.New(fixtureRoot)
	if err != nil {
		t.Fatalf("catalog.New(%q) failed: %v", fixtureRoot, err)
	}
	return c
}

func TestSearch_EmptyQuery(t *testing.T) {
	c := mustCatalog(t)
	hits := Search(c, "   ", "", 10)
	if len(hits) != 0 {
		t.Fatalf("Search with blank query returned %d hits, want none", len(hits))
	}
	// Empty, but not nil: a nil slice marshals to JSON null, and the tool
	// output schema declares "array". See outputSchemaFor in internal/mcpserver.
	if hits == nil {
		t.Error("Search returned a nil slice; want an empty non-nil slice")
	}
}

func TestSearch_FindsMatchAndRanksHeadingsHigher(t *testing.T) {
	c := mustCatalog(t)

	hits := Search(c, "sqlite", "", 10)
	if len(hits) == 0 {
		t.Fatal("expected at least one hit for 'sqlite'")
	}
	for _, h := range hits {
		if h.ID != "languages/go.md" {
			t.Errorf("unexpected hit from %q for query 'sqlite'", h.ID)
		}
	}
}

func TestSearch_TitleMatchOutranksBodyMatch(t *testing.T) {
	c := mustCatalog(t)

	// "Docker" appears in docker.md's title and body; "GHCR" appears only
	// in a heading. Searching "docker" should surface the title hit first.
	hits := Search(c, "docker", "", 10)
	if len(hits) == 0 {
		t.Fatal("expected hits for 'docker'")
	}
	top := hits[0]
	if top.ID != "docker.md" {
		t.Fatalf("top hit ID = %q, want docker.md", top.ID)
	}
	if top.Line != 1 {
		t.Errorf("top hit Line = %d, want 1 (title match)", top.Line)
	}
}

func TestSearch_ScopeFilter(t *testing.T) {
	c := mustCatalog(t)

	hits := Search(c, "guidelines", "python", 10)
	if len(hits) == 0 {
		t.Fatal("expected hits for scope=python")
	}
	for _, h := range hits {
		if h.ID != "languages/python.md" {
			t.Errorf("scope=python leaked hit from %q", h.ID)
		}
	}
}

func TestSearch_LimitClamping(t *testing.T) {
	c := mustCatalog(t)

	if got := clampLimit(0); got != defaultLimit {
		t.Errorf("clampLimit(0) = %d, want default %d", got, defaultLimit)
	}
	if got := clampLimit(-5); got != defaultLimit {
		t.Errorf("clampLimit(-5) = %d, want default %d", got, defaultLimit)
	}
	if got := clampLimit(1000); got != maxLimit {
		t.Errorf("clampLimit(1000) = %d, want max %d", got, maxLimit)
	}
	if got := clampLimit(5); got != 5 {
		t.Errorf("clampLimit(5) = %d, want 5", got)
	}

	hits := Search(c, "the", "", 1)
	if len(hits) > 1 {
		t.Errorf("Search with limit=1 returned %d hits", len(hits))
	}
}

func TestSearch_PerDocumentCap(t *testing.T) {
	hits := []Hit{
		{ID: "a.md", Score: 5},
		{ID: "a.md", Score: 4},
		{ID: "a.md", Score: 3},
		{ID: "a.md", Score: 2},
		{ID: "b.md", Score: 1},
	}
	capped := capPerDocument(hits, 3)
	if len(capped) != 4 {
		t.Fatalf("capPerDocument returned %d hits, want 4 (3 from a.md + 1 from b.md)", len(capped))
	}
	countA := 0
	for _, h := range capped {
		if h.ID == "a.md" {
			countA++
		}
	}
	if countA != 3 {
		t.Errorf("capPerDocument kept %d hits from a.md, want 3", countA)
	}
}

func TestScoring(t *testing.T) {
	tests := []struct {
		name    string
		matched int
		total   int
		weight  float64
		want    float64
	}{
		{"single token body line", 1, 1, bodyWeight, bodyWeight + 1}, // all tokens present bonus applies
		{"partial match no bonus", 1, 2, bodyWeight, bodyWeight},
		{"heading full match", 2, 2, headingWeight, headingWeight*2 + 2},
		{"title full match", 1, 1, titleWeight, titleWeight + 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scoreFor(tt.matched, tt.total, tt.weight)
			if got != tt.want {
				t.Errorf("scoreFor(%d, %d, %v) = %v, want %v", tt.matched, tt.total, tt.weight, got, tt.want)
			}
		})
	}
}

func TestEnclosingSection(t *testing.T) {
	sections := []catalog.Section{
		{Name: "First", Line: 3, EndLine: 5},
		{Name: "Second", Line: 6, EndLine: 10},
	}
	if got := enclosingSection(sections, 4); got != "First" {
		t.Errorf("enclosingSection(4) = %q, want First", got)
	}
	if got := enclosingSection(sections, 8); got != "Second" {
		t.Errorf("enclosingSection(8) = %q, want Second", got)
	}
	if got := enclosingSection(sections, 1); got != "" {
		t.Errorf("enclosingSection(1) = %q, want empty", got)
	}
}
