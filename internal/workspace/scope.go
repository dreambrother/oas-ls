package workspace

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/dreambrother/oas-ls/internal/file"
)

// Scope describes which files belong to the workspace index: the workspace
// roots and the directories excluded from indexing. The same scope is used for
// the initial scan and for per-file reindexing, so both apply identical rules.
type Scope struct {
	roots             []string
	excludeDirs       []string // cleaned, relative to each root
	excludedAbs       []string // absolute excluded directories
	indexWithoutRoots bool     // standalone mode: no workspace folders were configured
}

// CanonicalRoots returns the roots in canonical form, preserving their order
// and removing duplicates.
func CanonicalRoots(roots []string) []string {
	canonical := make([]string, 0, len(roots))
	seen := make(map[string]bool, len(roots))
	for _, root := range roots {
		resolved := file.CanonicalDir(root)
		if seen[resolved] {
			continue
		}
		seen[resolved] = true
		canonical = append(canonical, resolved)
	}
	return canonical
}

func NewScope(roots []string, excludeDirs []string) Scope {
	return newScope(roots, excludeDirs, len(roots) == 0)
}

// NewStrictScope creates a scope that only indexes files under its roots. Unlike
// NewScope, a scope with no roots indexes nothing. It is used when the last
// workspace folder was removed.
func NewStrictScope(roots []string, excludeDirs []string) Scope {
	return newScope(roots, excludeDirs, false)
}

func newScope(roots []string, excludeDirs []string, indexWithoutRoots bool) Scope {
	cleaned, _ := CleanExcludeDirs(excludeDirs)

	canonicalRoots := CanonicalRoots(roots)

	excludedAbs := make([]string, 0, len(canonicalRoots)*len(cleaned))
	for _, root := range canonicalRoots {
		for _, dir := range cleaned {
			excludedAbs = append(excludedAbs, file.CanonicalDir(filepath.Join(root, dir)))
		}
	}

	return Scope{
		roots:             canonicalRoots,
		excludeDirs:       cleaned,
		excludedAbs:       excludedAbs,
		indexWithoutRoots: indexWithoutRoots,
	}
}

// Roots returns the workspace roots.
func (s Scope) Roots() []string {
	return slices.Clone(s.roots)
}

// ExcludeDirs returns the cleaned directories excluded from indexing, relative
// to each workspace root.
func (s Scope) ExcludeDirs() []string {
	return slices.Clone(s.excludeDirs)
}

// Indexable reports whether path belongs to the index: it must have a
// supported YAML extension, must live under one of the workspace roots and
// must not be inside an excluded directory. When the scope was created with no
// roots in standalone mode (for example, no workspace folders were opened), any
// YAML file is indexable so opened documents still work. A strict scope without
// roots indexes nothing.
func (s Scope) Indexable(path string) bool {
	if !shouldIndex(path) {
		return false
	}

	canonical := file.CanonicalPath(path)
	if len(s.roots) > 0 {
		if !s.underRoot(canonical) {
			return false
		}
	} else if !s.indexWithoutRoots {
		return false
	}
	for _, dir := range s.excludedAbs {
		if isUnder(canonical, dir) {
			return false
		}
	}
	return true
}

func (s Scope) underRoot(path string) bool {
	for _, root := range s.roots {
		if isUnder(path, root) {
			return true
		}
	}
	return false
}

// isUnder reports whether path is dir itself or lies inside it.
func isUnder(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
