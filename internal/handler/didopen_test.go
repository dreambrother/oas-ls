package handler

import (
	"context"
	"testing"
	"time"

	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
)

// countingDebouncer records scheduled callbacks without running them. DidOpen
// must reindex immediately, so any scheduled callback is a regression.
type countingDebouncer struct {
	calls int
}

func (d *countingDebouncer) Debounce(string, time.Duration, func()) { d.calls++ }

func (d *countingDebouncer) Stop() {}

func (d *countingDebouncer) Cancel(string) {}

func TestDidOpen_ReindexesBuffer(t *testing.T) {
	store := document.NewStore()
	uri := lsp.DocumentURI("file:///tmp/schema.yaml")
	text := "Opened:\n  type: object\n"

	registry := &recordingRegistry{}
	debouncer := &countingDebouncer{}
	h := NewHandler(testutil.NewLogger(t), registry, store, debouncer)

	err := h.DidOpen(context.Background(), &lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{
			URI:        uri,
			LanguageID: "yaml",
			Version:    1,
			Text:       text,
		},
	})
	if err != nil {
		t.Fatalf("DidOpen: %v", err)
	}

	registry.mu.Lock()
	got, ok := registry.reindexed["/tmp/schema.yaml"]
	registry.mu.Unlock()
	if !ok {
		t.Fatal("Reindex was not called for /tmp/schema.yaml")
	}
	if got != text {
		t.Fatalf("reindexed text = %q, want %q", got, text)
	}
	if debouncer.calls != 0 {
		t.Fatalf("DidOpen must not debounce, but %d callbacks were scheduled", debouncer.calls)
	}
	if got, ok := store.Text(uri); !ok || got != text {
		t.Fatalf("document was not stored: ok=%v text=%q", ok, got)
	}
}

func TestDidOpen_NonFileURI(t *testing.T) {
	store := document.NewStore()
	registry := &recordingRegistry{}
	h := NewHandler(testutil.NewLogger(t), registry, store, &countingDebouncer{})
	uri := lsp.DocumentURI("untitled:Untitled-1")

	err := h.DidOpen(context.Background(), &lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{
			URI:        uri,
			LanguageID: "yaml",
			Version:    1,
			Text:       "Opened:\n  type: object\n",
		},
	})
	if err != nil {
		t.Fatalf("DidOpen: %v", err)
	}

	if _, ok := store.Text(uri); !ok {
		t.Fatal("document must stay open even when the URI is not a file URI")
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if len(registry.reindexed) != 0 {
		t.Fatalf("Reindex must not be called for a non-file URI, got %v", registry.reindexed)
	}
}

func TestDidOpen_ReplacesDiskIndexWithBuffer(t *testing.T) {
	h := newCompletionTestServer(t)
	uri, _ := loadTestdata(t, "definition/internal/components.yaml")
	content := "OnlyInBuffer:\n  type: object\n"

	if err := h.DidOpen(uri, "yaml", content); err != nil {
		t.Fatalf("didOpen: %v", err)
	}

	items := completionItems(t, h, uri, 0, 0)
	byLabel := make(map[string]lsp.CompletionItem, len(items))
	for _, item := range items {
		byLabel[item.Label] = item
	}

	item, ok := byLabel["OnlyInBuffer"]
	if !ok {
		t.Fatalf("completion %q not found in %v", "OnlyInBuffer", labelsOf(items))
	}
	if want := "#/OnlyInBuffer"; item.InsertText != want {
		t.Errorf("InsertText = %q, want %q", item.InsertText, want)
	}

	// Schemas from the on-disk version must be gone: the open buffer replaced
	// them.
	for _, stale := range []string{"CreateRequest", "CreateResult", "SomeType"} {
		if _, ok := byLabel[stale]; ok {
			t.Errorf("completion %q from the on-disk version is still present", stale)
		}
	}
}
