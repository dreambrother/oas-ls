package handler

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/owenrumney/go-lsp/lsp"
	"github.com/owenrumney/go-lsp/servertest"
)

func TestInitialize_NoOptions(t *testing.T) {
	fake := &FakeSchemaRegistry{}
	newTestServerWithRegistry(
		t,
		fake,
		servertest.WithInitializeParams(&lsp.InitializeParams{}),
	)

	if excludes := fake.IndexScope.ExcludeDirs(); len(excludes) != 0 {
		t.Fatal("expected no exclude dirs but was", excludes)
	}
}

func TestInitialize_WithOptions(t *testing.T) {
	fake := &FakeSchemaRegistry{}
	newTestServerWithRegistry(
		t,
		fake,
		servertest.WithInitializeParams(&lsp.InitializeParams{InitializationOptions: json.RawMessage(`{"excludeDirs":["vendor"]}`)}),
	)

	if excludes := fake.IndexScope.ExcludeDirs(); !slices.Equal(excludes, []string{"vendor"}) {
		t.Fatal("expected only 'vendor' exclude but was", excludes)
	}
}

func TestInitialize_InvalidExcludeDirsAreDropped(t *testing.T) {
	fake := &FakeSchemaRegistry{}
	newTestServerWithRegistry(
		t,
		fake,
		servertest.WithInitializeParams(&lsp.InitializeParams{
			InitializationOptions: json.RawMessage(`{"excludeDirs":["", " ", ".", "..", "../outside", "vendor/", "a/../vendor"]}`),
		}),
	)

	if excludes := fake.IndexScope.ExcludeDirs(); !slices.Equal(excludes, []string{"vendor"}) {
		t.Fatal("expected only 'vendor' to survive but was", excludes)
	}
}

func TestInitialize_NullOptions(t *testing.T) {
	fake := &FakeSchemaRegistry{}
	newTestServerWithRegistry(
		t,
		fake,
		servertest.WithInitializeParams(&lsp.InitializeParams{InitializationOptions: json.RawMessage(`null`)}),
	)

	if excludes := fake.IndexScope.ExcludeDirs(); len(excludes) != 0 {
		t.Fatal("expected no exclude dirs but was", excludes)
	}
}

func TestInitialize_MalformedOptions(t *testing.T) {
	fake := &FakeSchemaRegistry{}
	newTestServerWithRegistry(
		t,
		fake,
		servertest.WithInitializeParams(&lsp.InitializeParams{
			InitializationOptions: json.RawMessage(`{"excludeDirs":"vendor"}`),
		}),
	)

	if excludes := fake.IndexScope.ExcludeDirs(); len(excludes) != 0 {
		t.Fatal("expected no exclude dirs but was", excludes)
	}
}

func TestWorkspaceRoots(t *testing.T) {
	rootURI := lsp.DocumentURI("file:///worktree/root")
	rootURIPath, _ := file.ToPath(rootURI)
	rootPath := "/worktree/path"
	folders := []lsp.WorkspaceFolder{
		{URI: "file:///worktree/one", Name: "one"},
		{URI: "file:///worktree/two", Name: "two"},
	}

	tests := []struct {
		name   string
		params *lsp.InitializeParams
		want   []string
	}{
		{
			name:   "no roots",
			params: &lsp.InitializeParams{},
			want:   nil,
		},
		{
			name:   "root path",
			params: &lsp.InitializeParams{RootPath: &rootPath},
			want:   []string{rootPath},
		},
		{
			name:   "root uri wins over root path",
			params: &lsp.InitializeParams{RootURI: &rootURI, RootPath: &rootPath},
			want:   []string{rootURIPath},
		},
		{
			name: "workspace folders win over root uri",
			params: &lsp.InitializeParams{
				WorkspaceFolders: folders,
				RootURI:          &rootURI,
			},
			want: []string{"/worktree/one", "/worktree/two"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := workspaceRoots(t.Context(), testutil.NewLogger(t), tt.params)
			if !slices.Equal(got, tt.want) {
				t.Errorf("workspaceRoots() = %v, want %v", got, tt.want)
			}
		})
	}
}
