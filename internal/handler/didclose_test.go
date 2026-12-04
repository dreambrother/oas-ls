package handler

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
	"github.com/owenrumney/go-lsp/servertest"
)

// cancelRecordingDebouncer records the keys passed to Cancel without running
// any scheduled callback.
type cancelRecordingDebouncer struct {
	mu       sync.Mutex
	canceled []string
}

func (d *cancelRecordingDebouncer) Debounce(string, time.Duration, func()) {}

func (d *cancelRecordingDebouncer) Stop() {}

func (d *cancelRecordingDebouncer) Cancel(key string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.canceled = append(d.canceled, key)
}

func (d *cancelRecordingDebouncer) canceledKeys() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.canceled...)
}

func closeParams(uri lsp.DocumentURI) *lsp.DidCloseTextDocumentParams {
	return &lsp.DidCloseTextDocumentParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
	}
}

func openDocument(t *testing.T, store *document.Store, uri lsp.DocumentURI, text string) {
	t.Helper()
	if _, err := store.Open(&lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{
			URI:        uri,
			LanguageID: "yaml",
			Version:    1,
			Text:       text,
		},
	}); err != nil {
		t.Fatalf("open document: %v", err)
	}
}

func TestDidClose_ClosesDocument(t *testing.T) {
	store := document.NewStore()
	uri := lsp.DocumentURI("file:///tmp/schema.yaml")
	openDocument(t, store, uri, "Opened:\n  type: object\n")

	h := NewHandler(testutil.NewLogger(t), &recordingRegistry{}, store, &cancelRecordingDebouncer{})

	if err := h.DidClose(context.Background(), closeParams(uri)); err != nil {
		t.Fatalf("DidClose: %v", err)
	}

	if _, ok := store.Text(uri); ok {
		t.Fatal("document must be removed from the store after DidClose")
	}
}

func TestDidClose_CancelsPendingReindex(t *testing.T) {
	uri := lsp.DocumentURI("file:///tmp/schema.yaml")
	debouncer := &cancelRecordingDebouncer{}
	h := NewHandler(testutil.NewLogger(t), &recordingRegistry{}, document.NewStore(), debouncer)

	if err := h.DidClose(context.Background(), closeParams(uri)); err != nil {
		t.Fatalf("DidClose: %v", err)
	}

	if got := debouncer.canceledKeys(); len(got) != 1 || got[0] != string(uri) {
		t.Fatalf("Cancel calls = %v, want [%q]", got, uri)
	}
}

func TestDidClose_ReindexesFileFromDisk(t *testing.T) {
	store := document.NewStore()
	uri := lsp.DocumentURI("file:///tmp/schema.yaml")
	openDocument(t, store, uri, "OnlyInBuffer:\n  type: object\n")

	registry := &recordingRegistry{}
	h := NewHandler(testutil.NewLogger(t), registry, store, &cancelRecordingDebouncer{})

	if err := h.DidClose(context.Background(), closeParams(uri)); err != nil {
		t.Fatalf("DidClose: %v", err)
	}

	registry.mu.Lock()
	reindexedFromDisk := registry.reindexedFiles["/tmp/schema.yaml"]
	reindexedFromBuffer := len(registry.reindexed) != 0
	registry.mu.Unlock()

	if !reindexedFromDisk {
		t.Fatal("ReindexFile was not called for /tmp/schema.yaml")
	}
	if reindexedFromBuffer {
		t.Fatal("DidClose must reindex from disk, not from a buffer")
	}
}

func TestDidClose_NonFileURI(t *testing.T) {
	store := document.NewStore()
	uri := lsp.DocumentURI("untitled:Untitled-1")
	openDocument(t, store, uri, "Opened:\n  type: object\n")

	registry := &recordingRegistry{}
	debouncer := &cancelRecordingDebouncer{}
	h := NewHandler(testutil.NewLogger(t), registry, store, debouncer)

	if err := h.DidClose(context.Background(), closeParams(uri)); err != nil {
		t.Fatalf("DidClose must not fail for a non-file URI: %v", err)
	}

	if _, ok := store.Text(uri); ok {
		t.Fatal("document must stay closed even for a non-file URI")
	}

	registry.mu.Lock()
	reindexedFiles := len(registry.reindexedFiles)
	registry.mu.Unlock()
	if reindexedFiles != 0 {
		t.Fatalf("ReindexFile must not be called for a non-file URI, got %d call(s)", reindexedFiles)
	}

	if got := debouncer.canceledKeys(); len(got) != 1 || got[0] != string(uri) {
		t.Fatalf("Cancel calls = %v, want [%q]", got, uri)
	}
}

// TestDidClose_RestoresDiskContent checks the whole round trip: an open buffer
// shadows the on-disk version, and closing the document makes the registry fall
// back to the file contents again.
func TestDidClose_RestoresDiskContent(t *testing.T) {
	h := newCompletionTestServer(t)
	uri, _ := loadTestdata(t, "definition/internal/components.yaml")
	content := "OnlyInBuffer:\n  type: object\n"

	if err := h.DidOpen(uri, "yaml", content); err != nil {
		t.Fatalf("didOpen: %v", err)
	}

	byLabel := completionByLabel(t, h, uri)
	if _, ok := byLabel["OnlyInBuffer"]; !ok {
		t.Fatalf("completion %q not found after DidOpen", "OnlyInBuffer")
	}

	if err := h.DidClose(uri); err != nil {
		t.Fatalf("didClose: %v", err)
	}

	byLabel = completionByLabel(t, h, uri)
	if _, ok := byLabel["OnlyInBuffer"]; ok {
		t.Error("buffer-only schema is still present after DidClose")
	}
	for _, want := range []string{"CreateRequest", "CreateResult", "SomeType"} {
		if _, ok := byLabel[want]; !ok {
			t.Errorf("disk schema %q was not restored after DidClose", want)
		}
	}
}

func completionByLabel(t *testing.T, h *servertest.Harness, uri lsp.DocumentURI) map[string]lsp.CompletionItem {
	t.Helper()
	items := completionItems(t, h, uri, 0, 0)
	byLabel := make(map[string]lsp.CompletionItem, len(items))
	for _, item := range items {
		byLabel[item.Label] = item
	}
	return byLabel
}
