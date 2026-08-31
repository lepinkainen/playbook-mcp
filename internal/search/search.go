// Package search provides simple, dependency-free full-text search over a
// catalog.Catalog: tokenized, case-insensitive line matching with heading
// and title weighting.
package search

import (
	"sort"
	"strings"

	"github.com/lepinkainen/llm-shared-mcp/internal/catalog"
)

const (
	titleWeight   = 5.0
	headingWeight = 3.0
	bodyWeight    = 1.0

	defaultLimit = 10
	maxLimit     = 50
	maxPerDoc    = 3
	maxSnippet   = 240
)

// Hit is one matching line from one document.
type Hit struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	Section string  `json:"section,omitempty"`
	Line    int     `json:"line"`
	Snippet string  `json:"snippet"`
	Score   float64 `json:"score"`
}

// Search finds lines matching query across the catalog, optionally
// restricted to scope ("" or "all" means every scope). Results are sorted
// by score descending, then ID ascending, capped at limit (default 10 when
// limit <= 0, hard max 50), with at most 3 hits from any single document.
func Search(c *catalog.Catalog, query, scope string, limit int) []Hit {
	tokens := tokenize(query)
	if len(tokens) == 0 {
		return nil
	}
	limit = clampLimit(limit)

	var hits []Hit
	for _, e := range c.All() {
		if !scopeMatches(e.Scopes, scope) {
			continue
		}
		content, ok := c.Content(e.ID)
		if !ok {
			continue
		}
		hits = append(hits, searchEntry(e, content, tokens)...)
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].ID < hits[j].ID
	})

	hits = capPerDocument(hits, maxPerDoc)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func searchEntry(e *catalog.Entry, content string, tokens []string) []Hit {
	var hits []Hit

	if m := countMatches(strings.ToLower(e.Title), tokens); m > 0 {
		hits = append(hits, Hit{
			ID:      e.ID,
			Title:   e.Title,
			Line:    1,
			Snippet: capSnippet(e.Title),
			Score:   scoreFor(m, len(tokens), titleWeight),
		})
	}

	headingLines := make(map[int]bool, len(e.Sections))
	for _, s := range e.Sections {
		headingLines[s.Line] = true
	}

	lines := strings.Split(content, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		m := countMatches(strings.ToLower(trimmed), tokens)
		if m == 0 {
			continue
		}
		lineNum := i + 1
		weight := bodyWeight
		if headingLines[lineNum] {
			weight = headingWeight
		}

		snippet := trimmed
		if i+1 < len(lines) {
			if next := strings.TrimSpace(lines[i+1]); next != "" {
				snippet = trimmed + " " + next
			}
		}

		hits = append(hits, Hit{
			ID:      e.ID,
			Title:   e.Title,
			Section: enclosingSection(e.Sections, lineNum),
			Line:    lineNum,
			Snippet: capSnippet(snippet),
			Score:   scoreFor(m, len(tokens), weight),
		})
	}

	return hits
}

func scoreFor(matched, total int, weight float64) float64 {
	score := float64(matched) * weight
	if matched == total {
		score += float64(total) // bonus: all query tokens present on one line
	}
	return score
}

func enclosingSection(sections []catalog.Section, line int) string {
	for _, s := range sections {
		if line >= s.Line && line <= s.EndLine {
			return s.Name
		}
	}
	return ""
}

func tokenize(query string) []string {
	return strings.Fields(strings.ToLower(query))
}

func countMatches(lowerText string, tokens []string) int {
	n := 0
	for _, t := range tokens {
		if strings.Contains(lowerText, t) {
			n++
		}
	}
	return n
}

func scopeMatches(scopes []string, scope string) bool {
	if scope == "" || scope == "all" {
		return true
	}
	for _, s := range scopes {
		if s == scope {
			return true
		}
	}
	return false
}

func capSnippet(s string) string {
	r := []rune(s)
	if len(r) <= maxSnippet {
		return s
	}
	return string(r[:maxSnippet]) + "…"
}

func clampLimit(limit int) int {
	switch {
	case limit <= 0:
		return defaultLimit
	case limit > maxLimit:
		return maxLimit
	default:
		return limit
	}
}

func capPerDocument(hits []Hit, perDocLimit int) []Hit {
	counts := make(map[string]int)
	out := make([]Hit, 0, len(hits))
	for _, h := range hits {
		if counts[h.ID] >= perDocLimit {
			continue
		}
		counts[h.ID]++
		out = append(out, h)
	}
	return out
}
