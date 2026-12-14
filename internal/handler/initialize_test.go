package handler

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
	"github.com/owenrumney/go-lsp/servertest"
)

func TestInitialize_AdvertisesTextDocumentSync(t *testing.T) {
	fake := &FakeSchemaRegistry{}
	h := newTestServerWithRegistry(t, fake, servertest.WithInitializeParams(&lsp.InitializeParams{}))

	sync := h.InitResult.Capabilities.TextDocumentSync
	if sync == nil {
		t.Fatal("textDocumentSync capability is missing")
	}
	if sync.OpenClose == nil || !*sync.OpenClose {
		t.Error("openClose must be enabled")
	}
	if sync.Change != lsp.SyncIncremental {
		t.Errorf("change = %v, want incremental", sync.Change)
	}
	if sync.Save == nil {
		t.Error("save must be advertised so the client sends didSave")
	}
}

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

// Indexing must start on initialized, not on initialize: the client may not be
// ready to receive logs or send document notifications before that.
func TestInitialize_DoesNotIndex(t *testing.T) {
	fake := &FakeSchemaRegistry{}
	h := NewHandler(testutil.NewLogger(t), fake, document.NewStore(), &ImmediateDebouncer{})

	if _, err := h.Initialize(t.Context(), &lsp.InitializeParams{}); err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	if fake.indexed {
		t.Fatal("Initialize must not start indexing; waiting for initialized")
	}
}

func TestSupportsDynamicWatchedFiles(t *testing.T) {
	yes, no := true, false
	dynamic := func(v *bool) *lsp.DynamicRegistrationCapability {
		return &lsp.DynamicRegistrationCapability{DynamicRegistration: v}
	}

	tests := []struct {
		name string
		caps lsp.ClientCapabilities
		want bool
	}{
		{
			name: "no workspace capabilities",
			caps: lsp.ClientCapabilities{},
		},
		{
			name: "no watched files capabilities",
			caps: lsp.ClientCapabilities{Workspace: &lsp.WorkspaceClientCapabilities{}},
		},
		{
			name: "dynamic registration not set",
			caps: lsp.ClientCapabilities{Workspace: &lsp.WorkspaceClientCapabilities{
				DidChangeWatchedFiles: dynamic(nil),
			}},
		},
		{
			name: "dynamic registration disabled",
			caps: lsp.ClientCapabilities{Workspace: &lsp.WorkspaceClientCapabilities{
				DidChangeWatchedFiles: dynamic(&no),
			}},
		},
		{
			name: "dynamic registration enabled",
			caps: lsp.ClientCapabilities{Workspace: &lsp.WorkspaceClientCapabilities{
				DidChangeWatchedFiles: dynamic(&yes),
			}},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &Handler{clientCaps: tt.caps}
			if got := h.supportsDynamicWatchedFiles(); got != tt.want {
				t.Fatalf("supportsDynamicWatchedFiles() = %v, want %v", got, tt.want)
			}
		})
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
