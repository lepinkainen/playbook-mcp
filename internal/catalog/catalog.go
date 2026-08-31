// Package catalog indexes the markdown guidelines and templates that live in
// a mounted checkout of the llm-shared repository, and serves them back as
// structured Entry values. It is safe for concurrent use and re-scans the
// mounted directory on every Refresh call, since the directory is expected
// to be updated out-of-band by a manual `git pull`.
package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Section describes one H2-delimited section of a markdown document.
type Section struct {
	Name    string `json:"name"`     // H2 heading text, without the "## "
	Line    int    `json:"line"`     // 1-based line of the heading
	EndLine int    `json:"end_line"` // 1-based, inclusive, last line before next H2 (or EOF)
}

// Entry describes one indexed file: a guideline document or a template.
type Entry struct {
	ID           string    `json:"id"`                  // repo-relative slash path, e.g. "languages/go.md"
	Title        string    `json:"title"`               // first "# " heading; falls back to base filename
	Summary      string    `json:"summary"`             // first paragraph after H1, collapsed to one line, truncated
	Scopes       []string  `json:"scopes"`              // sorted, e.g. ["generic"] or ["generic","go"]
	Kind         string    `json:"kind"`                // "guideline" or "template"
	Sections     []Section `json:"sections"`            // H2 sections, nil for non-markdown
	ApproxTokens int       `json:"approx_tokens"`       // len(bytes)/4
	DestHint     string    `json:"dest_hint,omitempty"` // templates only: where to copy it in a consuming project

	absPath string
	modTime time.Time
	size    int64
	content string
}

// fileMeta is the lightweight, cheap-to-stat record used to detect changes
// between Refresh calls without re-reading file content.
type fileMeta struct {
	absPath string
	modTime time.Time
	size    int64
}

// Catalog is a thread-safe index of Entry values rooted at a directory.
type Catalog struct {
	mu      sync.RWMutex
	root    string
	entries map[string]*Entry
}

// New validates that root exists and is a directory, then performs an
// initial Refresh.
func New(root string) (*Catalog, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("catalog root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("catalog root %q is not a directory", root)
	}
	c := &Catalog{
		root:    root,
		entries: make(map[string]*Entry),
	}
	if err := c.Refresh(); err != nil {
		return nil, err
	}
	return c, nil
}

// Root returns the mounted directory this catalog indexes.
func (c *Catalog) Root() string {
	return c.root
}

// Refresh rescans the mounted directory, re-parsing only files whose mtime
// or size changed since the last Refresh, and applying mcp-index.json
// overrides if present. It is cheap to call frequently.
func (c *Catalog) Refresh() error {
	files, err := c.walk()
	if err != nil {
		return fmt.Errorf("catalog: walk root: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.entries == nil {
		c.entries = make(map[string]*Entry)
	}

	// Drop entries for files that no longer exist.
	for id := range c.entries {
		if _, ok := files[id]; !ok {
			delete(c.entries, id)
		}
	}

	// Add new files and re-parse changed ones.
	for id, meta := range files {
		existing, ok := c.entries[id]
		if ok && existing.modTime.Equal(meta.modTime) && existing.size == meta.size {
			continue
		}
		entry, err := parseEntry(id, meta)
		if err != nil {
			slog.Warn("catalog: failed to parse file", "id", id, "error", err)
			continue
		}
		c.entries[id] = entry
	}

	c.applyOverridesLocked()

	return nil
}

// List returns guideline entries. scope "" or "all" returns everything;
// otherwise only entries whose Scopes contain scope.
func (c *Catalog) List(scope string) []*Entry {
	return c.filterByKindScope("guideline", scope)
}

// Templates returns template entries filtered by scope the same way List
// filters guidelines.
func (c *Catalog) Templates(language string) []*Entry {
	return c.filterByKindScope("template", language)
}

func (c *Catalog) filterByKindScope(kind, scope string) []*Entry {
	c.mu.RLock()
	defer c.mu.RUnlock()

	var out []*Entry
	for _, e := range c.entries {
		if e.Kind != kind {
			continue
		}
		if scope != "" && scope != "all" && !slices.Contains(e.Scopes, scope) {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Get returns the entry for id, of any kind.
func (c *Catalog) Get(id string) (*Entry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.entries[id]
	return e, ok
}

// Content returns the full file text for id.
func (c *Catalog) Content(id string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.entries[id]
	if !ok {
		return "", false
	}
	return e.content, true
}

// matchSection finds the H2 section named by target, matched case-
// insensitively. A prefix match wins; failing that, any section containing
// target as a substring is accepted, so a model asking for "GoReleaser" still
// reaches a section titled "Releasing with GoReleaser".
func matchSection(sections []Section, target string) (Section, bool) {
	target = strings.ToLower(strings.TrimSpace(target))
	if target == "" {
		return Section{}, false
	}
	for _, s := range sections {
		if strings.HasPrefix(strings.ToLower(s.Name), target) {
			return s, true
		}
	}
	for _, s := range sections {
		if strings.Contains(strings.ToLower(s.Name), target) {
			return s, true
		}
	}
	return Section{}, false
}

// SectionContent returns the name and text of one H2 section, matched case-
// insensitively against Section.Name by prefix and then by substring. The
// returned name is the heading as written in the document, which may differ
// from the requested section; the text includes the heading line itself.
func (c *Catalog) SectionContent(id, section string) (name, content string, ok bool) {
	c.mu.RLock()
	e, found := c.entries[id]
	c.mu.RUnlock()
	if !found {
		return "", "", false
	}

	s, found := matchSection(e.Sections, section)
	if !found {
		return "", "", false
	}

	lines := splitLines(e.content)
	start := s.Line - 1
	end := s.EndLine
	if start < 0 || start >= len(lines) {
		return "", "", false
	}
	if end > len(lines) {
		end = len(lines)
	}
	return s.Name, strings.Join(lines[start:end], "\n"), true
}

// AppendTo appends text to document id, at the end of the named H2 section
// if section != "", otherwise at end of file. Re-parses the entry
// unconditionally so the new content is visible to the next Get without
// waiting for a Refresh. Returns the resolved section name (empty when
// section is empty) and the absolute path written.
//
// Must never call c.Refresh(): sync.Mutex is not reentrant and Refresh
// takes the same Lock. Re-parse the single entry inline instead.
func (c *Catalog) AppendTo(id, section, text string) (name, absPath string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[id]
	if !ok || entry.Kind != "guideline" {
		return "", "", fmt.Errorf("catalog: unknown guideline id %q", id)
	}

	lines := splitLines(entry.content)
	insertIdx := len(lines)
	if section != "" {
		s, found := matchSection(entry.Sections, section)
		if !found {
			return "", "", fmt.Errorf("catalog: unknown section %q in %q", section, id)
		}
		name = s.Name
		insertIdx = min(s.EndLine, len(lines))
	}

	// Trim trailing blank lines at the insertion point so a run of blanks
	// doesn't grow with every append, then splice in one blank separator
	// followed by the new text.
	end := insertIdx
	for insertIdx > 0 && strings.TrimSpace(lines[insertIdx-1]) == "" {
		insertIdx--
	}
	insert := append([]string{""}, splitLines(text)...)
	if end < len(lines) {
		// Not at EOF: restore a blank separator, so appended prose never
		// abuts the heading that follows the section.
		insert = append(insert, "")
	}
	newLines := make([]string, 0, len(lines)+len(insert))
	newLines = append(newLines, lines[:insertIdx]...)
	newLines = append(newLines, insert...)
	newLines = append(newLines, lines[end:]...)
	newContent := strings.Join(newLines, "\n") + "\n"

	absPath = entry.absPath
	if writeErr := writeFileAtomic(absPath, newContent); writeErr != nil {
		return "", "", writeErr
	}

	info, err := os.Stat(absPath)
	if err != nil {
		return "", "", fmt.Errorf("catalog: stat after write: %w", err)
	}
	newEntry, err := parseEntry(id, fileMeta{absPath: absPath, modTime: info.ModTime(), size: info.Size()})
	if err != nil {
		return "", "", fmt.Errorf("catalog: re-parse after write: %w", err)
	}
	c.entries[id] = newEntry

	return name, absPath, nil
}

// writeFileAtomic writes data to path via a temp file in the same directory
// followed by a rename, so a crash mid-write never leaves path truncated.
func writeFileAtomic(path, data string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return fmt.Errorf("catalog: create temp file: %w", err)
	}
	tmpPath := tmp.Name()

	_, writeErr := tmp.WriteString(data)
	closeErr := tmp.Close()
	if writeErr != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("catalog: write temp file: %w", writeErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("catalog: close temp file: %w", closeErr)
	}
	// Guideline docs are ordinary readable files (0644), matching every
	// other file in the checkout; not a secret, so gosec's 0600 default
	// doesn't apply here.
	if err := os.Chmod(tmpPath, 0o644); err != nil { // #nosec G302
		_ = os.Remove(tmpPath)
		return fmt.Errorf("catalog: chmod temp file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("catalog: rename temp file: %w", err)
	}
	return nil
}

// All returns every entry, sorted by ID.
func (c *Catalog) All() []*Entry {
	c.mu.RLock()
	defer c.mu.RUnlock()

	out := make([]*Entry, 0, len(c.entries))
	for _, e := range c.entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// walk scans the mounted directory and returns metadata for every file that
// should be indexed, keyed by repo-relative slash ID.
func (c *Catalog) walk() (map[string]fileMeta, error) {
	files := make(map[string]fileMeta)
	err := filepath.WalkDir(c.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != c.root && isExcludedDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}

		rel, err := filepath.Rel(c.root, path)
		if err != nil {
			return err
		}
		id := filepath.ToSlash(rel)
		if !shouldIndex(id) {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return err
		}
		files[id] = fileMeta{absPath: path, modTime: info.ModTime(), size: info.Size()}
		return nil
	})
	return files, err
}

func parseEntry(id string, meta fileMeta) (*Entry, error) {
	data, err := os.ReadFile(meta.absPath)
	if err != nil {
		return nil, err
	}
	content := string(data)

	e := &Entry{
		ID:           id,
		Kind:         classifyKind(id),
		Scopes:       classifyScopes(id),
		ApproxTokens: len(data) / 4,
		absPath:      meta.absPath,
		modTime:      meta.modTime,
		size:         meta.size,
		content:      content,
	}

	if strings.HasSuffix(id, ".md") {
		title, summary, sections := ParseMarkdown(content)
		if title == "" {
			title = filepath.Base(id)
		}
		e.Title = title
		e.Summary = summary
		e.Sections = sections
	} else {
		e.Title = filepath.Base(id)
	}

	if e.Kind == "template" {
		e.DestHint = destHint(id)
	}

	return e, nil
}

// --- mcp-index.json overrides ---

type overrideEntry struct {
	Title   string   `json:"title"`
	Summary string   `json:"summary"`
	Scopes  []string `json:"scopes"`
	Hidden  bool     `json:"hidden"`
}

type overrideFile struct {
	Entries map[string]overrideEntry `json:"entries"`
}

// applyOverridesLocked reads mcp-index.json from the catalog root, if
// present, and applies its overrides to already-parsed entries. Must be
// called with c.mu held for writing. A missing file is not an error; a
// malformed file is a logged warning.
//
// Overridden entries are shallow-copied before mutation: Get/All hand out
// *Entry pointers to callers who may still be holding them after the RLock
// that produced them is released, so mutating in place would race.
func (c *Catalog) applyOverridesLocked() {
	path := filepath.Join(c.root, "mcp-index.json")
	data, err := os.ReadFile(path) // #nosec G304 -- path is derived from the trusted catalog root, not user input
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("catalog: failed to read override file", "path", path, "error", err)
		}
		return
	}

	var ov overrideFile
	if err := json.Unmarshal(data, &ov); err != nil {
		slog.Warn("catalog: malformed override file, ignoring", "path", path, "error", err)
		return
	}

	for id, oe := range ov.Entries {
		entry, ok := c.entries[id]
		if !ok {
			continue
		}
		if oe.Hidden {
			delete(c.entries, id)
			continue
		}
		cp := *entry
		if oe.Title != "" {
			cp.Title = oe.Title
		}
		if oe.Summary != "" {
			cp.Summary = oe.Summary
		}
		if len(oe.Scopes) > 0 {
			scopes := append([]string(nil), oe.Scopes...)
			sort.Strings(scopes)
			cp.Scopes = scopes
		}
		c.entries[id] = &cp
	}
}
