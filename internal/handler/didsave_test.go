package handler

import (
	"context"
	"testing"

	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
)

func TestDidSave_ReindexesBufferAndCancelsDebounce(t *testing.T) {
	store := document.NewStore()
	uri := lsp.DocumentURI("file:///tmp/schema.yaml")
	text := "Saved:\n  type: object\n"
	openDocument(t, store, uri, text)

	registry := &recordingRegistry{}
	debouncer := &cancelRecordingDebouncer{}
	h := NewHandler(testutil.NewLogger(t), registry, store, debouncer)

	err := h.DidSave(context.Background(), &lsp.DidSaveTextDocumentParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
	})
	if err != nil {
		t.Fatalf("DidSave: %v", err)
	}

	if got := debouncer.canceledKeys(); len(got) != 1 || got[0] != string(uri) {
		t.Fatalf("Cancel calls = %v, want [%q]", got, uri)
	}
	if got, ok := registry.reindexedText("/tmp/schema.yaml"); !ok || got != text {
		t.Fatalf("reindexed = %q (ok=%v), want %q", got, ok, text)
	}
	if registry.reindexedFromDisk("/tmp/schema.yaml") {
		t.Error("DidSave must reindex from the buffer, not from disk")
	}
}

func TestDidSave_FallsBackToParamsText(t *testing.T) {
	uri := lsp.DocumentURI("file:///tmp/closed.yaml")
	text := "FromParams:\n  type: object\n"

	registry := &recordingRegistry{}
	h := NewHandler(testutil.NewLogger(t), registry, document.NewStore(), &cancelRecordingDebouncer{})

	err := h.DidSave(context.Background(), &lsp.DidSaveTextDocumentParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Text:         &text,
	})
	if err != nil {
		t.Fatalf("DidSave: %v", err)
	}

	if got, ok := registry.reindexedText("/tmp/closed.yaml"); !ok || got != text {
		t.Fatalf("reindexed = %q (ok=%v), want %q", got, ok, text)
	}
}
