package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	fileutil "github.com/dreambrother/oas-ls/internal/file"
)

func TestScope_Indexable(t *testing.T) {
	root1 := fileutil.CanonicalDir(t.TempDir())
	root2 := fileutil.CanonicalDir(t.TempDir())
	outside := fileutil.CanonicalDir(t.TempDir())
	scope := NewScope([]string{root1, root2}, []string{"vendor", "internal/generated"})

	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "yaml in first root", path: filepath.Join(root1, "schema.yaml"), want: true},
		{name: "yaml in second root", path: filepath.Join(root2, "schema.yaml"), want: true},
		{name: "excluded dir in first root", path: filepath.Join(root1, "vendor", "schema.yaml"), want: false},
		{name: "nested excluded dir in second root", path: filepath.Join(root2, "internal", "generated", "schema.yaml"), want: false},
		{name: "similar directory prefix", path: filepath.Join(root1, "vendor2", "schema.yaml"), want: true},
		{name: "unsupported extension", path: filepath.Join(root1, "schema.json"), want: false},
		{name: "no extension", path: filepath.Join(root1, "schema"), want: false},
		{name: "outside workspace roots", path: filepath.Join(outside, "schema.yaml"), want: false},
		{name: "outside root with similar prefix", path: filepath.Join(root1+"-other", "schema.yaml"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := scope.Indexable(tt.path); got != tt.want {
				t.Errorf("Indexable(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestScope_Indexable_NoRoots(t *testing.T) {
	scope := NewScope(nil, nil)
	if !scope.Indexable(filepath.Join(t.TempDir(), "schema.yaml")) {
		t.Error("a scope without roots must accept any YAML file so open documents work")
	}
}

func TestScope_StrictWithoutRoots(t *testing.T) {
	scope := NewStrictScope(nil, nil)
	if scope.Indexable(filepath.Join(t.TempDir(), "schema.yaml")) {
		t.Error("a strict scope without roots must not index any file")
	}
}

func TestScope_Indexable_SymlinkedRoot(t *testing.T) {
	realRoot := fileutil.CanonicalDir(t.TempDir())
	alias := filepath.Join(fileutil.CanonicalDir(t.TempDir()), "alias")
	if err := os.Symlink(realRoot, alias); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	scope := NewScope([]string{alias}, []string{"vendor"})
	if got := scope.Roots(); len(got) != 1 || got[0] != realRoot {
		t.Fatalf("Roots() = %v, want [%q]", got, realRoot)
	}

	if scope.Indexable(filepath.Join(alias, "vendor", "schema.yaml")) {
		t.Error("file inside vendor must not be indexable when opened via a symlinked root")
	}
	if !scope.Indexable(filepath.Join(alias, "schema.yaml")) {
		t.Error("file outside excluded dirs must be indexable when opened via a symlinked root")
	}
}

func TestNewScope_CleansExcludeDirs(t *testing.T) {
	root := t.TempDir()
	scope := NewScope([]string{root}, []string{"vendor/", ".", "..", "../outside", "/abs"})

	if got, want := scope.ExcludeDirs(), []string{"vendor"}; !slices.Equal(got, want) {
		t.Errorf("ExcludeDirs() = %v, want %v", got, want)
	}
	if scope.Indexable(filepath.Join(root, "vendor", "schema.yaml")) {
		t.Error("file inside vendor must not be indexable")
	}
}
