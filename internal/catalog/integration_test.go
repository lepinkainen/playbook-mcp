package catalog

import (
	"os"
	"testing"
)

// realRepoRoot is the real llm-shared checkout this server is built to
// serve. The test is skipped when that directory is absent (e.g. CI
// runners that don't have the sibling repo checked out).
const realRepoRoot = "/Users/shrike/projects/llm-shared"

func TestIntegration_RealRepo(t *testing.T) {
	if _, err := os.Stat(realRepoRoot); err != nil {
		t.Skipf("real llm-shared repo not present at %s: %v", realRepoRoot, err)
	}

	c, err := New(realRepoRoot)
	if err != nil {
		t.Fatalf("New(%q) failed: %v", realRepoRoot, err)
	}

	rootMD := []string{
		"README.md",
		"GITHUB.md",
		"docker.md",
		"project_tech_stack.md",
		"shell_commands.md",
		"versions.md",
	}
	languageMD := []string{
		"languages/go.md",
		"languages/python.md",
		"languages/javascript.md",
		"languages/swift.md",
		"languages/swiftui.md",
	}

	guidelines := c.List("all")
	for _, e := range guidelines {
		if e.ID == "PROJECT.md" {
			t.Error("PROJECT.md describes the source repository itself and must not be served as a guideline")
		}
	}
	guidelineIDs := make(map[string]bool, len(guidelines))
	for _, e := range guidelines {
		guidelineIDs[e.ID] = true
	}

	for _, id := range append(append([]string{}, rootMD...), languageMD...) {
		if !guidelineIDs[id] {
			t.Errorf("expected guideline %q to be indexed, was not found among %d guidelines", id, len(guidelines))
		}
	}

	goDoc, ok := c.Get("languages/go.md")
	if !ok {
		t.Fatal("languages/go.md not found")
	}
	if !equalStrings(goDoc.Scopes, []string{"go"}) {
		t.Errorf("languages/go.md Scopes = %v, want [go]", goDoc.Scopes)
	}

	dockerDoc, ok := c.Get("docker.md")
	if !ok {
		t.Fatal("docker.md not found")
	}
	if !equalStrings(dockerDoc.Scopes, []string{"generic", "go"}) {
		t.Errorf("docker.md Scopes = %v, want [generic go]", dockerDoc.Scopes)
	}

	golangci, ok := c.Get("templates/golangci.yml")
	if !ok {
		t.Fatal("templates/golangci.yml not found")
	}
	if golangci.Kind != "template" {
		t.Errorf("templates/golangci.yml Kind = %q, want template", golangci.Kind)
	}
	if !equalStrings(golangci.Scopes, []string{"go"}) {
		t.Errorf("templates/golangci.yml Scopes = %v, want [go]", golangci.Scopes)
	}
	if golangci.DestHint != ".golangci.yml" {
		t.Errorf("templates/golangci.yml DestHint = %q, want .golangci.yml", golangci.DestHint)
	}

	swiftui, ok := c.Get("languages/swiftui.md")
	if !ok {
		t.Fatal("languages/swiftui.md not found")
	}
	if len(swiftui.Sections) <= 10 {
		t.Errorf("languages/swiftui.md has %d sections, want more than 10", len(swiftui.Sections))
	}
}
