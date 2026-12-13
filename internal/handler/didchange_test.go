package handler

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/dreambrother/oas-ls/internal/workspace"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
)

// recordingRegistry remembers the text of the last Reindex call per file and
// which files were reindexed from disk via ReindexFile.
type recordingRegistry struct {
	mu             sync.Mutex
	reindexed      map[string]string
	reindexedFiles map[string]bool
}

func (reg *recordingRegistry) IndexAsync(context.Context, workspace.Scope) {}

func (reg *recordingRegistry) Schemas() []workspace.Schema { return nil }

func (reg *recordingRegistry) Reindex(_ context.Context, _ workspace.Scope, path string, text string) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if reg.reindexed == nil {
		reg.reindexed = make(map[string]string)
	}
	reg.reindexed[path] = text
}

func (reg *recordingRegistry) ReindexFile(_ context.Context, _ workspace.Scope, path string) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if reg.reindexedFiles == nil {
		reg.reindexedFiles = make(map[string]bool)
	}
	reg.reindexedFiles[path] = true
}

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

	registry.mu.Lock()
	got, ok := registry.reindexed["/tmp/schema.yaml"]
	registry.mu.Unlock()
	if !ok {
		t.Fatal("Reindex was not called for /tmp/schema.yaml")
	}
	if want := "second: 2\n"; got != want {
		t.Fatalf("reindexed text = %q, want %q", got, want)
	}
}
