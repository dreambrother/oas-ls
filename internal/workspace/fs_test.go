package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dreambrother/oas-ls/internal/testutil"
)

func TestIndexableFiles_RootsIntersection(t *testing.T) {
	files := newFS(t).IndexableFiles(
		t.Context(),
		[]string{"testdata", filepath.Join("testdata", "ws2")},
		nil,
	)

	// ws2 is a part of testdata, so it is walked twice; files must be reported once.
	want := []string{
		filepath.Join("testdata", "ws1", "components.yaml"),
		filepath.Join("testdata", "ws1", "not-openapi.yaml"),
		filepath.Join("testdata", "ws2", "api.yaml"),
		filepath.Join("testdata", "ws2", "internal", "search.yaml"),
	}
	if !slices.Equal(files, want) {
		t.Errorf("IndexableFiles() = %v, want %v", files, want)
	}
}

func TestIndexableFiles_ExcludeDirs(t *testing.T) {
	files := newFS(t).IndexableFiles(
		t.Context(),
		[]string{filepath.Join("testdata", "ws1"), filepath.Join("testdata", "ws2")},
		[]string{"internal/"},
	)

	if len(files) != 3 {
		t.Fatalf("expected 3 found files, but was %v", files)
	}
	for i, f := range []string{
		"testdata/ws1/components.yaml",
		"testdata/ws1/not-openapi.yaml",
		"testdata/ws2/api.yaml",
	} {
		if files[i] != f {
			t.Errorf("file %q not found in %v", f, files)
		}
	}
}

func TestCleanExcludeDirs(t *testing.T) {
	abs, err := filepath.Abs(filepath.Join("testdata", "ws1"))
	if err != nil {
		t.Fatal(err)
	}

	cleaned, dropped := CleanExcludeDirs([]string{
		"", " ", ".", "..", "../outside", abs, "vendor", "vendor/", "internal/../vendor", "  internal/ ",
	})

	if want := []string{"internal", "vendor"}; !slices.Equal(cleaned, want) {
		t.Errorf("cleaned = %v, want %v", cleaned, want)
	}
	if want := []string{".", "..", "../outside", abs}; !slices.Equal(dropped, want) {
		t.Errorf("dropped = %v, want %v", dropped, want)
	}
}

func TestIndexableFiles_SkipsVCSDirs(t *testing.T) {
	root := t.TempDir()
	writeSpec := func(rel string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte("Foo:\n  type: object\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	for _, rel := range []string{
		"spec.yaml",
		"vendor/dep.yaml",
		".git/config.yaml",
		"nested/.git/objects/pack.yaml",
		".hg/x.yaml",
		".svn/y.yaml",
	} {
		writeSpec(rel)
	}

	files := newFS(t).IndexableFiles(t.Context(), []string{root}, nil)

	want := []string{
		filepath.Join(root, "spec.yaml"),
		filepath.Join(root, "vendor", "dep.yaml"),
	}
	if !slices.Equal(files, want) {
		t.Errorf("IndexableFiles() = %v, want %v (VCS dirs must be skipped)", files, want)
	}
}

func TestIndexableFiles_UnreadableRoot(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")

	files := newFS(t).IndexableFiles(t.Context(), []string{missing}, nil)
	if len(files) != 0 {
		t.Errorf("IndexableFiles() = %v, want none for an unreadable root", files)
	}
}

func TestIndexableFiles_StopsOnCancelledContext(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "spec.yaml"), []byte("Foo:\n  type: object\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	files := newFS(t).IndexableFiles(ctx, []string{root}, nil)
	if len(files) != 0 {
		t.Errorf("IndexableFiles() = %v, want none once the context is cancelled", files)
	}
}

func TestIndexableFiles_InvalidExcludeDoesNotSkipRoot(t *testing.T) {
	root := t.TempDir()
	spec := filepath.Join(root, "spec.yaml")
	if err := os.WriteFile(spec, []byte("Foo:\n  type: object\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	files := newFS(t).IndexableFiles(
		t.Context(),
		[]string{root},
		[]string{".", "", ".."},
	)

	if !slices.Equal(files, []string{spec}) {
		t.Errorf("IndexableFiles() = %v, want [%s]", files, spec)
	}
}

func newFS(t *testing.T) *FS {
	return &FS{testutil.NewLogger(t)}
}
