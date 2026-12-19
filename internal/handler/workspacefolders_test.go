package handler

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/dreambrother/oas-ls/internal/workspace"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
	"github.com/owenrumney/go-lsp/servertest"
)

func writeWorkspaceYAML(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func hasSchema(schemas []workspace.Schema, path, name string) bool {
	for _, s := range schemas {
		if s.File == path && s.Name == name {
			return true
		}
	}
	return false
}

func waitForCondition(t *testing.T, message string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal(message)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestInitialize_AdvertisesWorkspaceFolders(t *testing.T) {
	h := newTestServer(t)

	ws := h.InitResult.Capabilities.Workspace
	if ws == nil || ws.WorkspaceFolders == nil {
		t.Fatal("workspace.workspaceFolders capability is missing")
	}
	folders := ws.WorkspaceFolders
	if folders.Supported == nil || !*folders.Supported {
		t.Error("workspaceFolders.supported must be true")
	}
	if folders.ChangeNotifications == nil || !*folders.ChangeNotifications {
		t.Error("workspaceFolders.changeNotifications must be true")
	}
}

func TestDidChangeWorkspaceFolders_UpdatesScope(t *testing.T) {
	root1 := file.CanonicalDir(t.TempDir())
	root2 := file.CanonicalDir(t.TempDir())
	fake := &FakeSchemaRegistry{}
	h := NewHandler(testutil.NewLogger(t), fake, document.NewStore(), &ImmediateDebouncer{})
	ctx := context.Background()

	if _, err := h.Initialize(ctx, &lsp.InitializeParams{
		WorkspaceFolders:      []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root1), Name: "one"}},
		InitializationOptions: json.RawMessage(`{"excludeDirs":["vendor"]}`),
	}); err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	// The invalid folder URI must be skipped, and the duplicate add must not
	// schedule another root scan.
	err := h.DidChangeWorkspaceFolders(ctx, &lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Added: []lsp.WorkspaceFolder{
				{URI: file.ToDocumentURI(root2), Name: "two"},
				{URI: "untitled:Untitled-1", Name: "invalid"},
			},
		},
	})
	if err != nil {
		t.Fatalf("DidChangeWorkspaceFolders(add): %v", err)
	}
	if fake.indexCalls != 1 {
		t.Fatalf("index calls = %d, want 1", fake.indexCalls)
	}
	if want := []string{root1, root2}; !slices.Equal(fake.IndexScope.Roots(), want) {
		t.Errorf("indexed scope roots = %v, want %v", fake.IndexScope.Roots(), want)
	}
	if want := []string{"vendor"}; !slices.Equal(fake.IndexScope.ExcludeDirs(), want) {
		t.Errorf("indexed scope exclude dirs = %v, want %v", fake.IndexScope.ExcludeDirs(), want)
	}

	err = h.DidChangeWorkspaceFolders(ctx, &lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Added: []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root2), Name: "two"}},
		},
	})
	if err != nil {
		t.Fatalf("DidChangeWorkspaceFolders(duplicate): %v", err)
	}
	if fake.indexCalls != 1 {
		t.Fatalf("duplicate add scheduled a rescan: index calls = %d", fake.indexCalls)
	}

	err = h.DidChangeWorkspaceFolders(ctx, &lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Removed: []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root1), Name: "one"}},
		},
	})
	if err != nil {
		t.Fatalf("DidChangeWorkspaceFolders(remove): %v", err)
	}
	if fake.indexCalls != 2 {
		t.Fatalf("index calls = %d, want 2", fake.indexCalls)
	}
	if want := []string{root2}; !slices.Equal(fake.IndexScope.Roots(), want) {
		t.Errorf("indexed scope roots = %v, want %v", fake.IndexScope.Roots(), want)
	}
	if want := []string{"vendor"}; !slices.Equal(fake.IndexScope.ExcludeDirs(), want) {
		t.Errorf("indexed scope exclude dirs = %v, want %v", fake.IndexScope.ExcludeDirs(), want)
	}
	if want := []string{root2}; !slices.Equal(h.currentScope().Roots(), want) {
		t.Errorf("scope roots = %v, want %v", h.currentScope().Roots(), want)
	}

	err = h.DidChangeWorkspaceFolders(ctx, &lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Removed: []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root2), Name: "two"}},
		},
	})
	if err != nil {
		t.Fatalf("DidChangeWorkspaceFolders(remove last): %v", err)
	}
	if fake.indexCalls != 3 {
		t.Fatalf("index calls = %d, want 3", fake.indexCalls)
	}
	if got := fake.IndexScope.Roots(); len(got) != 0 {
		t.Errorf("indexed scope roots = %v, want none", got)
	}
	if fake.IndexScope.Indexable(filepath.Join(root2, "schema.yaml")) {
		t.Error("scope after removing the last root must not index files")
	}
}

func TestApplyRootChanges(t *testing.T) {
	tests := []struct {
		name    string
		current []string
		added   []string
		removed []string
		want    []string
	}{
		{
			name:    "add and remove",
			current: []string{"/one"},
			added:   []string{"/two"},
			removed: []string{"/one"},
			want:    []string{"/two"},
		},
		{
			name:    "duplicate add and unknown remove are ignored",
			current: []string{"/one", "/two"},
			added:   []string{"/two", "/three"},
			removed: []string{"/unknown"},
			want:    []string{"/one", "/two", "/three"},
		},
		{
			name:    "remove and add the same folder keeps it",
			current: []string{"/one"},
			added:   []string{"/one"},
			removed: []string{"/one"},
			want:    []string{"/one"},
		},
		{
			name:    "nested roots are tracked independently",
			current: []string{"/parent", "/parent/child"},
			removed: []string{"/parent"},
			want:    []string{"/parent/child"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := applyRootChanges(tt.current, tt.added, tt.removed)
			if !slices.Equal(got, tt.want) {
				t.Errorf("applyRootChanges() = %v, want %v", got, tt.want)
			}
		})
	}
}

func newWorkspaceRegistryServer(
	t *testing.T,
	roots []string,
	caps lsp.ClientCapabilities,
) (*servertest.Harness, *workspace.QueuedRegistry) {
	t.Helper()
	log := testutil.NewLogger(t)
	registry := workspace.NewQueuedRegistry(workspace.NewRegistry(log, workspace.NewFS(log)))
	folders := make([]lsp.WorkspaceFolder, len(roots))
	for i, root := range roots {
		folders[i] = lsp.WorkspaceFolder{
			URI:  file.ToDocumentURI(root),
			Name: filepath.Base(root),
		}
	}
	h := newTestServerWithRegistry(
		t,
		registry,
		servertest.WithInitializeParams(&lsp.InitializeParams{
			WorkspaceFolders: folders,
			Capabilities:     caps,
		}),
	)
	if len(roots) > 0 {
		waitForWorkspaceIndex(t, registry)
	}
	return h, registry
}

func TestDidChangeWorkspaceFolders_NoOpOnStandaloneKeepsOpenDocs(t *testing.T) {
	unknownRoot := file.CanonicalDir(t.TempDir())
	schemaPath := file.CanonicalPath(filepath.Join(t.TempDir(), "schema.yaml"))

	h, registry := newWorkspaceRegistryServer(t, nil, lsp.ClientCapabilities{})
	uri := file.ToDocumentURI(schemaPath)
	if err := h.DidOpen(uri, "yaml", "Opened:\n  type: object\n"); err != nil {
		t.Fatalf("didOpen: %v", err)
	}
	waitForCondition(t, "standalone open document was not indexed", func() bool {
		return hasSchema(registry.Schemas(), schemaPath, "Opened")
	})

	if err := h.DidChangeWorkspaceFolders(&lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Removed: []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(unknownRoot), Name: "unknown"}},
		},
	}); err != nil {
		t.Fatalf("DidChangeWorkspaceFolders(no-op): %v", err)
	}
	_ = completionItems(t, h, uri, 0, 0)
	waitForRegistryIdle(t, registry)

	if !hasSchema(registry.Schemas(), schemaPath, "Opened") {
		t.Fatal("a no-op workspace folder event disabled standalone open document indexing")
	}
}

func TestDidChangeWorkspaceFolders_RemovingLastRootStaysEmpty(t *testing.T) {
	root := file.CanonicalDir(t.TempDir())
	onePath := file.CanonicalPath(writeWorkspaceYAML(t, root, "one.yaml", "One:\n  type: object\n"))

	h, registry := newWorkspaceRegistryServer(t, []string{root}, lsp.ClientCapabilities{})
	waitForCondition(t, "initial root was not indexed", func() bool {
		return hasSchema(registry.Schemas(), onePath, "One")
	})

	if err := h.DidChangeWorkspaceFolders(&lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Removed: []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root), Name: "root"}},
		},
	}); err != nil {
		t.Fatalf("DidChangeWorkspaceFolders(remove last): %v", err)
	}
	waitForCondition(t, "removing the last root did not clear the index", func() bool {
		return len(registry.Schemas()) == 0
	})

	uri := file.ToDocumentURI(onePath)
	if err := h.DidOpen(uri, "yaml", "Edited:\n  type: object\n"); err != nil {
		t.Fatalf("didOpen: %v", err)
	}
	if err := h.DidChangeWatchedFiles(&lsp.DidChangeWatchedFilesParams{
		Changes: []lsp.FileEvent{{URI: uri, Type: lsp.FileChanged}},
	}); err != nil {
		t.Fatalf("didChangeWatchedFiles: %v", err)
	}
	syncRegistry(t, h, registry, uri)

	if got := registry.Schemas(); len(got) != 0 {
		t.Fatalf("files were re-added after removing the last root: %v", got)
	}
}

func TestDidChangeWorkspaceFolders_AddsAndRemovesRoots(t *testing.T) {
	root1 := file.CanonicalDir(t.TempDir())
	root2 := file.CanonicalDir(t.TempDir())
	onePath := file.CanonicalPath(writeWorkspaceYAML(t, root1, "one.yaml", "One:\n  type: object\n"))
	twoPath := file.CanonicalPath(writeWorkspaceYAML(t, root2, "two.yaml", "Two:\n  type: object\n"))

	h, registry := newWorkspaceRegistryServer(t, []string{root1}, lsp.ClientCapabilities{})
	waitForCondition(t, "initial root was not indexed", func() bool {
		return hasSchema(registry.Schemas(), onePath, "One")
	})

	if err := h.DidChangeWorkspaceFolders(&lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Added: []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root2), Name: "two"}},
		},
	}); err != nil {
		t.Fatalf("DidChangeWorkspaceFolders(add): %v", err)
	}
	waitForCondition(t, "added root was not indexed", func() bool {
		schemas := registry.Schemas()
		return hasSchema(schemas, onePath, "One") && hasSchema(schemas, twoPath, "Two")
	})

	if err := h.DidChangeWorkspaceFolders(&lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Removed: []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root1), Name: "one"}},
		},
	}); err != nil {
		t.Fatalf("DidChangeWorkspaceFolders(remove): %v", err)
	}
	waitForCondition(t, "removed root still has schemas in the index", func() bool {
		schemas := registry.Schemas()
		return !hasSchema(schemas, onePath, "One") && hasSchema(schemas, twoPath, "Two")
	})
}

func TestDidChangeWorkspaceFolders_OpenBufferInAddedRootWins(t *testing.T) {
	root := file.CanonicalDir(t.TempDir())
	componentsPath := file.CanonicalPath(writeWorkspaceYAML(t, root, "components.yaml", "Disk:\n  type: object\n"))
	otherPath := file.CanonicalPath(writeWorkspaceYAML(t, root, "other.yaml", "Other:\n  type: object\n"))

	h, registry := newWorkspaceRegistryServer(t, nil, lsp.ClientCapabilities{})
	uri := file.ToDocumentURI(componentsPath)
	if err := h.DidOpen(uri, "yaml", "OnlyInBuffer:\n  type: object\n"); err != nil {
		t.Fatalf("didOpen: %v", err)
	}
	waitForCondition(t, "open buffer was not indexed", func() bool {
		return hasSchema(registry.Schemas(), componentsPath, "OnlyInBuffer")
	})

	if err := h.DidChangeWorkspaceFolders(&lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Added: []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root), Name: "root"}},
		},
	}); err != nil {
		t.Fatalf("DidChangeWorkspaceFolders: %v", err)
	}
	syncRegistry(t, h, registry, uri)

	schemas := registry.Schemas()
	if !hasSchema(schemas, otherPath, "Other") {
		t.Fatalf("added root was not scanned: %v", schemas)
	}
	if !hasSchema(schemas, componentsPath, "OnlyInBuffer") {
		t.Errorf("open buffer schema was lost after adding its root: %v", schemas)
	}
	if hasSchema(schemas, componentsPath, "Disk") {
		t.Errorf("on-disk schema replaced the open buffer after adding its root: %v", schemas)
	}
}

func TestDidChangeWorkspaceFolders_ReregistersWatchers(t *testing.T) {
	root1 := file.CanonicalDir(t.TempDir())
	root2 := file.CanonicalDir(t.TempDir())
	writeWorkspaceYAML(t, root1, "one.yaml", "One:\n  type: object\n")

	yes := true
	caps := lsp.ClientCapabilities{
		Workspace: &lsp.WorkspaceClientCapabilities{
			DidChangeWatchedFiles: &lsp.DynamicRegistrationCapability{DynamicRegistration: &yes},
		},
	}
	h, _ := newWorkspaceRegistryServer(t, []string{root1}, caps)

	var firstID string
	waitForCondition(t, "initial watcher registration was not sent", func() bool {
		regs := watcherRegistrations(t, h.ClientRequests())
		if len(regs) == 0 {
			return false
		}
		firstID = regs[0].Registrations[0].ID
		return true
	})
	wantFirst := filepath.ToSlash(filepath.Join(root1, "**/*.{yaml,yml,YAML,YML}"))
	if got := watcherGlobs(t, watcherRegistrations(t, h.ClientRequests())[0].Registrations[0]); !slices.Equal(got, []string{wantFirst}) {
		t.Errorf("initial watcher globs = %v, want [%q]", got, wantFirst)
	}

	if err := h.DidChangeWorkspaceFolders(&lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Removed: []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root1), Name: "one"}},
			Added:   []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root2), Name: "two"}},
		},
	}); err != nil {
		t.Fatalf("DidChangeWorkspaceFolders: %v", err)
	}

	var secondID string
	waitForCondition(t, "watchers were not re-registered for the new roots", func() bool {
		reqs := h.ClientRequests()
		regs := watcherRegistrations(t, reqs)
		if len(regs) < 2 {
			return false
		}
		if !unregisteredWatcher(t, reqs, firstID) {
			return false
		}
		secondID = regs[1].Registrations[0].ID
		return secondID != firstID
	})

	regs := watcherRegistrations(t, h.ClientRequests())
	want := filepath.ToSlash(filepath.Join(root2, "**/*.{yaml,yml,YAML,YML}"))
	if got := watcherGlobs(t, regs[1].Registrations[0]); !slices.Equal(got, []string{want}) {
		t.Errorf("new watcher globs = %v, want [%q]", got, want)
	}
	if !registrationBeforeUnregistration(t, h.ClientRequests(), secondID, firstID) {
		t.Error("new watcher registration must happen before unregistering the old one")
	}

	if err := h.DidChangeWorkspaceFolders(&lsp.DidChangeWorkspaceFoldersParams{
		Event: lsp.WorkspaceFoldersChangeEvent{
			Removed: []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(root2), Name: "two"}},
		},
	}); err != nil {
		t.Fatalf("DidChangeWorkspaceFolders(remove last): %v", err)
	}
	waitForCondition(t, "watcher for the last root was not unregistered", func() bool {
		reqs := h.ClientRequests()
		return unregisteredWatcherCount(t, reqs, secondID) > 0 &&
			len(watcherRegistrations(t, reqs)) == 2
	})
}

func watcherRegistrations(t *testing.T, requests []servertest.ClientRequest) []lsp.RegistrationParams {
	t.Helper()
	var res []lsp.RegistrationParams
	for _, req := range requests {
		if req.Method != "client/registerCapability" {
			continue
		}
		var params lsp.RegistrationParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			t.Fatalf("unmarshal registration params: %v", err)
		}
		for _, reg := range params.Registrations {
			if reg.Method == "workspace/didChangeWatchedFiles" {
				res = append(res, lsp.RegistrationParams{Registrations: []lsp.Registration{reg}})
			}
		}
	}
	return res
}

func watcherGlobs(t *testing.T, registration lsp.Registration) []string {
	t.Helper()
	var opts lsp.DidChangeWatchedFilesRegistrationOptions
	if err := json.Unmarshal(registration.RegisterOptions, &opts); err != nil {
		t.Fatalf("unmarshal registration options: %v", err)
	}
	globs := make([]string, 0, len(opts.Watchers))
	for _, w := range opts.Watchers {
		globs = append(globs, w.GlobPattern)
	}
	return globs
}

func registrationBeforeUnregistration(
	t *testing.T,
	requests []servertest.ClientRequest,
	registeredID string,
	unregisteredID string,
) bool {
	t.Helper()
	registerPos, unregisterPos := -1, -1
	for i, req := range requests {
		switch req.Method {
		case "client/registerCapability":
			var params lsp.RegistrationParams
			if err := json.Unmarshal(req.Params, &params); err != nil {
				t.Fatalf("unmarshal registration params: %v", err)
			}
			for _, reg := range params.Registrations {
				if reg.ID == registeredID {
					registerPos = i
				}
			}
		case "client/unregisterCapability":
			var params lsp.UnregistrationParams
			if err := json.Unmarshal(req.Params, &params); err != nil {
				t.Fatalf("unmarshal unregistration params: %v", err)
			}
			for _, unreg := range params.Unregisterations {
				if unreg.ID == unregisteredID {
					unregisterPos = i
				}
			}
		}
	}
	return registerPos >= 0 && unregisterPos >= 0 && registerPos < unregisterPos
}

func unregisteredWatcher(t *testing.T, requests []servertest.ClientRequest, id string) bool {
	t.Helper()
	return unregisteredWatcherCount(t, requests, id) > 0
}

func unregisteredWatcherCount(t *testing.T, requests []servertest.ClientRequest, id string) int {
	t.Helper()
	count := 0
	for _, req := range requests {
		if req.Method != "client/unregisterCapability" {
			continue
		}
		var params lsp.UnregistrationParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			t.Fatalf("unmarshal unregistration params: %v", err)
		}
		for _, unreg := range params.Unregisterations {
			if unreg.ID == id && unreg.Method == "workspace/didChangeWatchedFiles" {
				count++
			}
		}
	}
	return count
}
