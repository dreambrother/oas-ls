package handler

import (
	"context"
	"testing"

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
	changedUri := lsp.DocumentURI("file:///tmp/chanded.yaml")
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
