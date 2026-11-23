package workspace

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type FS struct {
	log     *slog.Logger
}

func NewFS(log *slog.Logger) *FS {
	return &FS{log: log}
}

// vcsDirs hold repository metadata, never specs, so they are skipped
// unconditionally. They are matched by name, which also covers nested
// occurrences (for example copied trees).
var vcsDirs = map[string]bool{
	".git": true,
	".hg":  true,
	".svn": true,
}

// CleanExcludeDirs normalizes directories that are resolved relative to a
// workspace root: it trims entries, drops the ones that cannot be resolved
// inside the root (absolute paths, ".", ".." and paths escaping the root) and
// removes duplicates. Dropped entries are returned so callers can report them.
func CleanExcludeDirs(dirs []string) (cleaned, dropped []string) {
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if filepath.IsAbs(d) {
			dropped = append(dropped, d)
			continue
		}
		d = filepath.Clean(d)
		if d == "." || d == ".." || strings.HasPrefix(d, ".."+string(filepath.Separator)) {
			dropped = append(dropped, d)
			continue
		}
		cleaned = append(cleaned, d)
	}
	slices.Sort(cleaned)
	return slices.Compact(cleaned), dropped
}

func (w *FS) IndexableFiles(ctx context.Context, roots []string, excludeDirs []string) []string {
	log := w.log.With("operation", "workspace files")
	excludeDirs, _ = CleanExcludeDirs(excludeDirs)

	var toIndex []string
	seen := make(map[string]bool)
	for _, f := range roots {
		exclude := make(map[string]bool)
		for _, d := range excludeDirs {
			exclude[filepath.Join(f, d)] = true
		}

		err := filepath.WalkDir(f, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return fs.SkipAll
			}
			if err != nil {
				if path == f {
					return err // root is unreadable
				}
				log.WarnContext(ctx, "skip unreadable entry", "path", path, "error", err)
				return nil
			}
			if d.IsDir() {
				if vcsDirs[d.Name()] || exclude[path] {
					return fs.SkipDir
				}
				return nil
			}
			if !seen[path] && shouldIndex(path) {
				toIndex = append(toIndex, path)
				seen[path] = true
			}
			return nil
		})
		if err != nil {
			log.WarnContext(ctx, "skip unreadable root", "root", f, "error", err)
			continue
		}
		if ctx.Err() != nil {
			break
		}
	}
	return toIndex
}

var supportedExts = map[string]bool{
	".yaml": true,
	".yml":  true,
	".YAML": true,
	".YML":  true,
}

func shouldIndex(path string) bool {
	return supportedExts[filepath.Ext(path)]
}

func (w *FS) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}
