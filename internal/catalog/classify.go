package catalog

import (
	"path/filepath"
	"sort"
	"strings"
)

// isExcludedDir reports whether a directory (by basename) must never be
// descended into.
func isExcludedDir(name string) bool {
	switch name {
	case ".git", ".claude", ".pi", "__pycache__":
		return true
	default:
		return false
	}
}

// shouldIndex reports whether the file at the given repo-relative slash ID
// is part of the content this server serves. See the package-level content
// list: root *.md, languages/*.md, utils/**/*.md, everything under
// templates/, scripts/*, and create-gh-labels.sh.
func shouldIndex(id string) bool {
	switch {
	case id == "LICENSE":
		return false
	case id == "mcp-index.json":
		return false
	case id == "PROJECT.md":
		// The source repository's own PROJECT.md describes that repository,
		// including a submodule distribution model that no longer applies to
		// anyone reading it through this server. Serving it as guidance would
		// mislead. The PROJECT.md convention itself is documented in README.md.
		return false
	case strings.HasPrefix(id, "templates/"):
		return true
	case strings.HasPrefix(id, "scripts/"):
		return true
	case id == "create-gh-labels.sh":
		return true
	case strings.HasPrefix(id, "languages/"):
		return strings.HasSuffix(id, ".md")
	case strings.HasPrefix(id, "utils/"):
		return strings.HasSuffix(id, ".md")
	case !strings.Contains(id, "/"):
		// Root-level file.
		return strings.HasSuffix(id, ".md")
	default:
		return false
	}
}

// classifyKind determines whether an indexed file is a guideline (prose
// documentation) or a template (a starter/config file to be copied into a
// consuming project).
func classifyKind(id string) string {
	switch {
	case strings.HasPrefix(id, "templates/"):
		return "template"
	case strings.HasPrefix(id, "scripts/"):
		return "template"
	case id == "create-gh-labels.sh":
		return "template"
	default:
		return "guideline"
	}
}

func classifyScopes(id string) []string {
	if classifyKind(id) == "template" {
		return templateScopes(id)
	}
	return guidelineScopes(id)
}

// extraScopeOverrides is a small table of path -> extra scopes for files
// that don't fit the one-scope-per-path convention. docker.md is titled
// "Docker Setup for Go Projects" but roughly half its content (GHCR,
// compose, security practices) is language-agnostic, so it carries both
// "generic" and "go".
var extraScopeOverrides = map[string][]string{
	"docker.md": {"go"},
}

func guidelineScopes(id string) []string {
	scopes := []string{"generic"}
	if strings.HasPrefix(id, "languages/") {
		lang := strings.TrimSuffix(filepath.Base(id), ".md")
		scopes = []string{lang}
	}
	if extra, ok := extraScopeOverrides[id]; ok {
		scopes = append(scopes, extra...)
	}
	return sortedUnique(scopes)
}

// Template basename -> scope tables. Matched on the exact basename, never
// loose substring matching, so "gitignore-go" never also matches "python".
var (
	templateGoBasenames = map[string]bool{
		"golangci.yml":       true,
		"gitignore-go":       true,
		"Dockerfile-go-pure": true,
		"Dockerfile-go-cgo":  true,
		"go-ci.yml":          true,
		"go-ci-advanced.yml": true,
		"go-release.yml":     true,
	}
	templateJSBasenames = map[string]bool{
		"gitignore-js": true,
		"js-ci.yml":    true,
	}
	templatePyBasenames = map[string]bool{
		"gitignore-python": true,
		"python-ci.yml":    true,
	}
	templateSwiftBasenames = map[string]bool{
		"airbnb.swiftformat": true,
	}
)

func templateScopes(id string) []string {
	base := filepath.Base(id)
	switch {
	case templateGoBasenames[base]:
		return []string{"go"}
	case templateJSBasenames[base]:
		return []string{"javascript"}
	case templatePyBasenames[base]:
		return []string{"python"}
	case templateSwiftBasenames[base]:
		return []string{"swift"}
	default:
		return []string{"generic"}
	}
}

// destHints maps a template's full repo-relative ID to where it should be
// copied in a consuming project. Entries with no known destination are
// simply absent, and destHint returns "".
//
// templates/airbnb.swiftformat is deliberately absent rather than overlooked:
// it belongs next to the Swift sources, and that directory differs per project
// ("apple/", "tray/"), so there is no single correct path. A wrong hint is
// worse than none, since callers check the hint against what is on disk.
var destHints = map[string]string{
	"templates/golangci.yml":                        ".golangci.yml",
	"templates/gitignore-go":                        ".gitignore",
	"templates/gitignore-js":                        ".gitignore",
	"templates/gitignore-python":                    ".gitignore",
	"templates/Taskfile.yml":                        "Taskfile.yml",
	"templates/github/workflows/go-ci.yml":          ".github/workflows/ci.yml",
	"templates/github/workflows/go-ci-advanced.yml": ".github/workflows/ci.yml",
	"templates/github/workflows/go-release.yml":     ".github/workflows/release.yml",
	"templates/github/workflows/js-ci.yml":          ".github/workflows/ci.yml",
	"templates/github/workflows/python-ci.yml":      ".github/workflows/ci.yml",
	"templates/docker/Dockerfile-go-pure":           "Dockerfile",
	"templates/docker/Dockerfile-go-cgo":            "Dockerfile",
	"templates/docker/github-workflows-docker.yml":  ".github/workflows/docker-build.yml",
	"templates/docker/docker-compose.yml":           "docker-compose.yml",
	"templates/docker/.dockerignore":                ".dockerignore",
	"templates/github/dependabot.yml":               ".github/dependabot.yml",
	"templates/README.md":                           "README.md",
	"templates/CHANGELOG.md":                        "CHANGELOG.md",
	"create-gh-labels.sh":                           "scripts/create-gh-labels.sh",
	"scripts/update_versions.py":                    "scripts/update_versions.py",
}

func destHint(id string) string {
	return destHints[id]
}

func sortedUnique(ss []string) []string {
	seen := make(map[string]bool, len(ss))
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
