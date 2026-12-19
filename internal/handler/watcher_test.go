package handler

import (
	"context"
	"testing"

	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
)

func TestDidChangeWatchedFiles_FileCreatedAndChanged(t *testing.T) {
	registry := &recordingRegistry{}
	debouncer := &ImmediateDebouncer{}
	store := document.NewStore()
	h := NewHandler(testutil.NewLogger(t), registry, store, debouncer)
	ctx := context.Background()

	createdUri := lsp.DocumentURI("file:///tmp/created.yaml")
	changedUri := lsp.DocumentURI("file:///tmp/changed.yaml")
	h.DidChangeWatchedFiles(ctx, &lsp.DidChangeWatchedFilesParams{
		Changes: []lsp.FileEvent{
			{
				URI:  createdUri,
				Type: lsp.FileCreated,
			},
			{
				URI:  changedUri,
				Type: lsp.FileChanged,
			},
		},
	})

	if !registry.reindexedFromDisk("/tmp/created.yaml") {
		t.Error("Reindex was not called for /tmp/created.yaml")
	}
	if !registry.reindexedFromDisk("/tmp/changed.yaml") {
		t.Error("Reindex was not called for /tmp/changed.yaml")
	}
}

func TestDidChangeWatchedFiles_FileDeleted(t *testing.T) {
	registry := &recordingRegistry{}
	debouncer := &ImmediateDebouncer{}
	store := document.NewStore()
	h := NewHandler(testutil.NewLogger(t), registry, store, debouncer)
	ctx := context.Background()

	uri := lsp.DocumentURI("file:///tmp/removed.yaml")
	h.DidChangeWatchedFiles(ctx, &lsp.DidChangeWatchedFilesParams{
		Changes: []lsp.FileEvent{
			{
				URI:  uri,
				Type: lsp.FileDeleted,
			},
		},
	})

	if !registry.removed("/tmp/removed.yaml") {
		t.Error("Remove was not called for /tmp/removed.yaml")
	}
}

func TestDidChangeWatchedFiles_SkipsOpenDocument(t *testing.T) {
	store := document.NewStore()
	uri := lsp.DocumentURI("file:///tmp/open.yaml")
	openDocument(t, store, uri, "Opened:\n  type: object\n")

	registry := &recordingRegistry{}
	h := NewHandler(testutil.NewLogger(t), registry, store, &ImmediateDebouncer{})
	ctx := context.Background()

	for _, typ := range []lsp.FileChangeType{lsp.FileChanged, lsp.FileDeleted} {
		err := h.DidChangeWatchedFiles(ctx, &lsp.DidChangeWatchedFilesParams{
			Changes: []lsp.FileEvent{{URI: uri, Type: typ}},
		})
		if err != nil {
			t.Fatalf("DidChangeWatchedFiles(%v): %v", typ, err)
		}
	}

	if n := registry.diskReindexCount(); n != 0 {
		t.Errorf("ReindexFile called %d time(s) for an open document", n)
	}
	if registry.removed("/tmp/open.yaml") {
		t.Error("Remove was called for an open document")
	}
	if got := registry.reindexedTexts(); len(got) != 0 {
		t.Errorf("watcher events must not reindex an open document, got %v", got)
	}
}

func TestDidChangeWatchedFiles_ContinuesAfterInvalidURI(t *testing.T) {
	registry := &recordingRegistry{}
	h := NewHandler(testutil.NewLogger(t), registry, document.NewStore(), &ImmediateDebouncer{})

	err := h.DidChangeWatchedFiles(context.Background(), &lsp.DidChangeWatchedFilesParams{
		Changes: []lsp.FileEvent{
			{URI: lsp.DocumentURI("untitled:Untitled-1"), Type: lsp.FileCreated},
			{URI: lsp.DocumentURI("file:///tmp/after-invalid.yaml"), Type: lsp.FileCreated},
		},
	})
	if err != nil {
		t.Fatalf("DidChangeWatchedFiles: %v", err)
	}

	if !registry.reindexedFromDisk("/tmp/after-invalid.yaml") {
		t.Error("events after an invalid URI must still be processed")
	}
}

// TestDidChangeWatchedFiles_OpenDocumentKeepsBuffer checks the whole path: a
// watched-files event for an open document must not replace its buffer-based
// index with on-disk schemas.
func TestDidChangeWatchedFiles_OpenDocumentKeepsBuffer(t *testing.T) {
	h, registry := newIndexedTestServer(t)
	uri, _ := loadTestdata(t, "definition/internal/components.yaml")
	path, err := file.ToPath(uri)
	if err != nil {
		t.Fatalf("uri to path: %v", err)
	}
	path = file.CanonicalPath(path)
	content := "OnlyInBuffer:\n  type: object\n"

	if err := h.DidOpen(uri, "yaml", content); err != nil {
		t.Fatalf("didOpen: %v", err)
	}

	err = h.DidChangeWatchedFiles(&lsp.DidChangeWatchedFilesParams{
		Changes: []lsp.FileEvent{
			{URI: uri, Type: lsp.FileChanged},
			{URI: uri, Type: lsp.FileDeleted},
		},
	})
	if err != nil {
		t.Fatalf("didChangeWatchedFiles: %v", err)
	}
	syncRegistry(t, h, registry, uri)

	schemas := registry.Schemas()
	if !hasSchema(schemas, path, "OnlyInBuffer") {
		t.Error("buffer-only schema is missing after watched-files events")
	}
	if hasSchema(schemas, path, "CreateRequest") {
		t.Error("on-disk schema replaced the open buffer after watched-files events")
	}
}
