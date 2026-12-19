package handler

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
)

// firstCallDebouncer keeps only the first callback per key, so a handler that
// captures the document text at schedule time is caught reindexing stale
// content.
type firstCallDebouncer struct {
	mu    sync.Mutex
	calls map[string]func()
}

func (d *firstCallDebouncer) Debounce(key string, _ time.Duration, f func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.calls == nil {
		d.calls = make(map[string]func())
	}
	if _, ok := d.calls[key]; !ok {
		d.calls[key] = f
	}
}

func (d *firstCallDebouncer) Stop() {}

func (d *firstCallDebouncer) Cancel(string) {}

func (d *firstCallDebouncer) fire() {
	d.mu.Lock()
	calls := d.calls
	d.calls = nil
	d.mu.Unlock()
	for _, f := range calls {
		f()
	}
}

func TestDidChange_CallbackAfterCloseDoesNotReindex(t *testing.T) {
	store := document.NewStore()
	uri := lsp.DocumentURI("file:///tmp/schema.yaml")
	openDocument(t, store, uri, "First:\n  type: object\n")

	registry := &recordingRegistry{}
	debouncer := &firstCallDebouncer{}
	h := NewHandler(testutil.NewLogger(t), registry, store, debouncer)
	ctx := context.Background()

	err := h.DidChange(ctx, &lsp.DidChangeTextDocumentParams{
		TextDocument: lsp.VersionedTextDocumentIdentifier{
			TextDocumentIdentifier: lsp.TextDocumentIdentifier{URI: uri},
			Version:                2,
		},
		ContentChanges: []lsp.TextDocumentContentChangeEvent{{Text: "Second:\n  type: object\n"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.DidClose(ctx, closeParams(uri)); err != nil {
		t.Fatal(err)
	}

	// The callback was captured before close and may already be running when
	// close arrives; it must not reindex the closed buffer.
	debouncer.fire()

	if _, ok := registry.reindexedText("/tmp/schema.yaml"); ok {
		t.Fatal("closed buffer was reindexed by a debounced callback")
	}
	if !registry.reindexedFromDisk("/tmp/schema.yaml") {
		t.Fatal("DidClose did not reindex the file from disk")
	}
}

func TestDidChange_ReindexesLatestText(t *testing.T) {
	store := document.NewStore()
	uri := lsp.DocumentURI("file:///tmp/schema.yaml")
	if _, err := store.Open(&lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{URI: uri, LanguageID: "yaml", Version: 1, Text: "openapi: 3.0.0\n"},
	}); err != nil {
		t.Fatal(err)
	}

	registry := &recordingRegistry{}
	debouncer := &firstCallDebouncer{}
	h := NewHandler(testutil.NewLogger(t), registry, store, debouncer)
	ctx := context.Background()

	for i, text := range []string{"first: 1\n", "second: 2\n"} {
		err := h.DidChange(ctx, &lsp.DidChangeTextDocumentParams{
			TextDocument: lsp.VersionedTextDocumentIdentifier{
				TextDocumentIdentifier: lsp.TextDocumentIdentifier{URI: uri},
				Version:                i + 2,
			},
			ContentChanges: []lsp.TextDocumentContentChangeEvent{{Text: text}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// Run the callback captured on the first edit: whichever callback fires,
	// the handler must reindex the current document text.
	debouncer.fire()

	got, ok := registry.reindexedText("/tmp/schema.yaml")
	if !ok {
		t.Fatal("Reindex was not called for /tmp/schema.yaml")
	}
	if want := "second: 2\n"; got != want {
		t.Fatalf("reindexed text = %q, want %q", got, want)
	}
}
