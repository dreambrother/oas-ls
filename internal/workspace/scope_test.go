package workspace

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestScope_Indexable(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := scope.Indexable(tt.path); got != tt.want {
				t.Errorf("Indexable(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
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
