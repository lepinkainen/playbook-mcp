package catalog

import (
	"regexp"
	"strings"
)

var (
	h1Re        = regexp.MustCompile(`^#\s+(.+)$`)
	h2Re        = regexp.MustCompile(`^##\s+(.+)$`)
	wsRe        = regexp.MustCompile(`\s+`)
	numListRe   = regexp.MustCompile(`^\d+[.)]\s+`)
	linkRe      = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	boldRe      = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	italicStar  = regexp.MustCompile(`\*([^*]+)\*`)
	italicUnder = regexp.MustCompile(`_([^_]+)_`)
	codeRe      = regexp.MustCompile("`([^`]+)`")
)

// ParseMarkdown extracts the title, summary, and H2 sections from raw
// markdown content, using only the standard library.
func ParseMarkdown(content string) (title, summary string, sections []Section) {
	lines := splitLines(content)
	t, idx, found := parseTitle(lines)
	title = t
	startIdx := 0
	if found {
		startIdx = idx + 1
	}
	summary = extractSummary(lines, startIdx)
	sections = parseSections(lines)
	return title, summary, sections
}

// splitLines splits content into lines, dropping the single trailing empty
// element produced by a final newline so line numbers line up with what a
// human sees in an editor.
func splitLines(content string) []string {
	lines := strings.Split(content, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}

func isFenceMarker(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")
}

// parseTitle scans for the first "# " heading line outside any fenced code
// block, returning its (trimmed) text and its 0-based line index.
func parseTitle(lines []string) (title string, lineIdx int, found bool) {
	inFence := false
	for i, line := range lines {
		if isFenceMarker(line) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if m := h1Re.FindStringSubmatch(line); m != nil {
			return strings.TrimSpace(m[1]), i, true
		}
	}
	return "", -1, false
}

// parseSections scans for "## " heading lines outside any fenced code
// block, computing each section's inclusive EndLine as the line before the
// next H2 (or EOF).
func parseSections(lines []string) []Section {
	var sections []Section
	inFence := false
	for i, line := range lines {
		if isFenceMarker(line) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if m := h2Re.FindStringSubmatch(line); m != nil {
			sections = append(sections, Section{
				Name: strings.TrimSpace(m[1]),
				Line: i + 1,
			})
		}
	}
	for i := range sections {
		if i+1 < len(sections) {
			sections[i].EndLine = sections[i+1].Line - 1
		} else {
			sections[i].EndLine = len(lines)
		}
	}
	return sections
}

// extractSummary finds the first prose paragraph after the title, skipping
// blank lines, heading lines, fenced code blocks, blockquote/callout lines,
// table rows, and thematic breaks. If no prose paragraph exists before the
// document ends, the first list item found (if any) is used instead.
func extractSummary(lines []string, startIdx int) string {
	inFence := false
	var prose []string
	firstListItem := ""

	flush := func() string {
		var s string
		if len(prose) > 0 {
			s = strings.Join(prose, " ")
		} else {
			s = firstListItem
		}
		return truncateWords(collapseWhitespace(stripMarkdown(s)), 200)
	}

	for i := startIdx; i < len(lines); i++ {
		line := lines[i]
		if isFenceMarker(line) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}

		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			if len(prose) > 0 {
				return flush()
			}
		case strings.HasPrefix(trimmed, "#"):
			if len(prose) > 0 {
				return flush()
			}
		case strings.HasPrefix(trimmed, ">"):
			// skip blockquote/callout
		case strings.HasPrefix(trimmed, "|"):
			// skip table row or separator
		case isThematicBreak(trimmed):
			// skip horizontal rule
		case isListItem(trimmed):
			if firstListItem == "" {
				firstListItem = stripListMarker(trimmed)
			}
		default:
			prose = append(prose, trimmed)
		}
	}
	return flush()
}

func isThematicBreak(trimmed string) bool {
	compact := strings.ReplaceAll(trimmed, " ", "")
	if len(compact) < 3 {
		return false
	}
	for _, r := range []rune{'-', '*', '_'} {
		if strings.Count(compact, string(r)) == len(compact) {
			return true
		}
	}
	return false
}

func isListItem(trimmed string) bool {
	if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
		return true
	}
	return numListRe.MatchString(trimmed)
}

func stripListMarker(trimmed string) string {
	if m := numListRe.FindString(trimmed); m != "" {
		return strings.TrimSpace(trimmed[len(m):])
	}
	if len(trimmed) > 2 {
		return strings.TrimSpace(trimmed[2:])
	}
	return ""
}

// stripMarkdown collapses common inline markdown syntax down to its
// display text: links to their label, bold/italic/code spans to their
// content.
func stripMarkdown(s string) string {
	s = linkRe.ReplaceAllString(s, "$1")
	s = boldRe.ReplaceAllString(s, "$1")
	s = italicStar.ReplaceAllString(s, "$1")
	s = italicUnder.ReplaceAllString(s, "$1")
	s = codeRe.ReplaceAllString(s, "$1")
	return s
}

func collapseWhitespace(s string) string {
	return strings.TrimSpace(wsRe.ReplaceAllString(s, " "))
}

// truncateWords truncates s to at most max runes, breaking on a word
// boundary and appending an ellipsis if truncation occurred.
func truncateWords(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	cut := r[:maxRunes]
	if idx := strings.LastIndexByte(string(cut), ' '); idx > 0 {
		cut = []rune(string(cut)[:idx])
	}
	return strings.TrimRight(string(cut), " ,.;:") + "…"
}
