package file

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCanonicalPath_CleansDotSegments(t *testing.T) {
	root := mustCanonicalDir(t, t.TempDir())

	got := CanonicalPath(filepath.Join(root, "sub", "..", ".", "schema.yaml"))
	want := filepath.Join(root, "schema.yaml")
	if got != want {
		t.Errorf("CanonicalPath() = %q, want %q", got, want)
	}
}

func TestCanonicalPath_ResolvesSymlinkedParent(t *testing.T) {
	realRoot := mustCanonicalDir(t, t.TempDir())
	alias := filepath.Join(mustCanonicalDir(t, t.TempDir()), "alias")
	if err := os.Symlink(realRoot, alias); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	got := CanonicalPath(filepath.Join(alias, "schema.yaml"))
	want := filepath.Join(realRoot, "schema.yaml")
	if got != want {
		t.Errorf("CanonicalPath() = %q, want %q", got, want)
	}
}

func TestCanonicalPath_KeepsFinalSymlink(t *testing.T) {
	root := mustCanonicalDir(t, t.TempDir())
	target := filepath.Join(root, "target.yaml")
	if err := os.WriteFile(target, []byte("Foo:\n  type: object\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	if got := CanonicalPath(link); got != link {
		t.Errorf("CanonicalPath() = %q, want %q", got, link)
	}
}

func TestCanonicalPath_ResolvesSymlinkBeforeMissingPart(t *testing.T) {
	realRoot := mustCanonicalDir(t, t.TempDir())
	alias := filepath.Join(mustCanonicalDir(t, t.TempDir()), "alias")
	if err := os.Symlink(realRoot, alias); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	got := CanonicalPath(filepath.Join(alias, "missing", "schema.yaml"))
	want := filepath.Join(realRoot, "missing", "schema.yaml")
	if got != want {
		t.Errorf("CanonicalPath() = %q, want %q", got, want)
	}
}

func TestCanonicalPath_AllowsMissingFile(t *testing.T) {
	root := mustCanonicalDir(t, t.TempDir())

	got := CanonicalPath(filepath.Join(root, "missing.yaml"))
	want := filepath.Join(root, "missing.yaml")
	if got != want {
		t.Errorf("CanonicalPath() = %q, want %q", got, want)
	}
}

func TestCanonicalPath_AllowsMissingParent(t *testing.T) {
	root := mustCanonicalDir(t, t.TempDir())

	got := CanonicalPath(filepath.Join(root, "missing", "sub", "schema.yaml"))
	want := filepath.Join(root, "missing", "sub", "schema.yaml")
	if got != want {
		t.Errorf("CanonicalPath() = %q, want %q", got, want)
	}
}

func TestCanonicalDir_ResolvesSymlink(t *testing.T) {
	realRoot := mustCanonicalDir(t, t.TempDir())
	alias := filepath.Join(mustCanonicalDir(t, t.TempDir()), "alias")
	if err := os.Symlink(realRoot, alias); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	if got := CanonicalDir(alias); got != realRoot {
		t.Errorf("CanonicalDir() = %q, want %q", got, realRoot)
	}
}

func mustCanonicalDir(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks(%q): %v", path, err)
	}
	return resolved
}
