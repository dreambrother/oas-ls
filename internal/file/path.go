package file

import (
	"slices"
	"errors"
	"io/fs"
	"path/filepath"
)

// CanonicalDir returns an absolute, cleaned path with all symlinks resolved.
// Missing trailing components are kept as-is. It is best effort: when the path
// cannot be resolved, the absolute cleaned path is returned.
func CanonicalDir(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return resolveExisting(filepath.Clean(abs))
}

// CanonicalPath returns an absolute, cleaned path for a file. Symlinks in the
// parent directory are resolved, but the final element is preserved: a
// symlinked file keeps the name it was opened with, so relative $refs and
// deletion still refer to the link rather than its target.
//
// It is best effort: when the parent cannot be resolved, the absolute cleaned
// path is returned. This also covers paths to files that no longer exist.
func CanonicalPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	abs = filepath.Clean(abs)

	dir, base := filepath.Split(abs)
	if base == "" { // the path is a root or ends with a separator
		return CanonicalDir(abs)
	}
	return filepath.Join(resolveExisting(dir), base)
}

// resolveExisting resolves symlinks in the longest existing prefix of path and
// appends the missing suffix unchanged.
func resolveExisting(path string) string {
	existing := filepath.Clean(path)
	var missing []string

	for {
		resolved, err := filepath.EvalSymlinks(existing)
		if err == nil {
			for _, m := range slices.Backward(missing) {
				resolved = filepath.Join(resolved, m)
			}
			return resolved
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return path
		}

		parent := filepath.Dir(existing)
		if parent == existing {
			return path
		}
		missing = append(missing, filepath.Base(existing))
		existing = parent
	}
}
