package handler

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/dreambrother/oas-ls/internal/workspace"
	"github.com/owenrumney/go-lsp/lsp"
	"github.com/owenrumney/go-lsp/servertest"
)

func TestCompletion(t *testing.T) {
	h, registry := newIndexedTestServer(t)

	if h.InitResult == nil || h.InitResult.Capabilities.CompletionProvider == nil {
		t.Fatal("expected the server to advertise completionProvider")
	}
	wantTriggers := []string{`"`, `'`, `#`, `/`}
	if got := h.InitResult.Capabilities.CompletionProvider.TriggerCharacters; !slices.Equal(got, wantTriggers) {
		t.Errorf("triggerCharacters = %v, want %v", got, wantTriggers)
	}

	uri, content := loadTestdata(t, "definition/internal/search.yaml")
	if err := h.DidOpen(uri, "yaml", content); err != nil {
		t.Fatalf("didOpen: %v", err)
	}
	syncRegistry(t, h, registry, uri)

	// line 17 is "$ref: '#/components/schemas/SearchResult'"
	items := completionItems(t, h, uri, 17, 40)
	if len(items) == 0 {
		t.Fatal("expected completions, got none")
	}
	if !strings.HasPrefix(items[0].InsertText, "#/") {
		t.Errorf("first item = %q, want a type from the current document first", items[0].InsertText)
	}

	byLabel := make(map[string]lsp.CompletionItem, len(items))
	for _, item := range items {
		byLabel[item.Label] = item
	}
	for label, wantInsert := range map[string]string{
		"SearchRequest": "#/components/schemas/SearchRequest", // current file
		"SearchResult":  "#/components/schemas/SearchResult",  // current file
		"CreateRequest": "components.yaml#/CreateRequest",     // sibling file
		"SomeType":      "components.yaml#/SomeType",          // sibling file
	} {
		item, ok := byLabel[label]
		if !ok {
			t.Errorf("completion %q not found in %v", label, labelsOf(items))
			continue
		}
		if item.InsertText != wantInsert {
			t.Errorf("%s: InsertText = %q, want %q", label, item.InsertText, wantInsert)
		}
		if item.FilterText != wantInsert {
			t.Errorf("%s: FilterText = %q, want %q", label, item.FilterText, wantInsert)
		}
		if item.LabelDetails == nil || item.LabelDetails.Description != wantInsert {
			t.Errorf("%s: LabelDetails.Description = %v, want %q", label, item.LabelDetails, wantInsert)
		}
		if item.TextEdit != nil {
			t.Errorf("%s: unexpected TextEdit %+v", label, item.TextEdit)
		}
	}
}

func TestCompletion_OutsideRefValue(t *testing.T) {
	h, registry := newIndexedTestServer(t)

	uri, content := loadTestdata(t, "definition/internal/search.yaml")
	if err := h.DidOpen(uri, "yaml", content); err != nil {
		t.Fatalf("didOpen: %v", err)
	}
	syncRegistry(t, h, registry, uri)

	// line 2 is "  summary: Search"
	if items := completionItems(t, h, uri, 2, 5); len(items) != 0 {
		t.Errorf("expected no completions outside $ref, got %v", labelsOf(items))
	}
}

func TestCompletion_DocumentNotFound(t *testing.T) {
	h, _ := newIndexedTestServer(t)

	if items := completionItems(t, h, "file:///missing.yaml", 0, 0); len(items) != 0 {
		t.Errorf("expected no completions for an unopened document, got %v", labelsOf(items))
	}
}

func newIndexedTestServer(t *testing.T) (*servertest.Harness, *workspace.QueuedRegistry) {
	t.Helper()
	log := testutil.NewLogger(t)
	registry := workspace.NewQueuedRegistry(workspace.NewRegistry(log, workspace.NewFS(log)))
	h := newTestServerWithRegistry(
		t,
		registry,
		servertest.WithInitializeParams(&lsp.InitializeParams{
			WorkspaceFolders: []lsp.WorkspaceFolder{
				{URI: file.ToDocumentURI(testutil.LoadTestDir(t, "definition")), Name: "testdata"},
			},
		}),
	)

	// Indexing is asynchronous now. Wait for the initial scan so that later
	// didOpen calls cannot be overwritten by a still-running scan.
	waitForWorkspaceIndex(t, registry)
	return h, registry
}

func waitForRegistryIdle(t *testing.T, registry *workspace.QueuedRegistry) {
	t.Helper()
	if err := registry.Wait(t.Context()); err != nil {
		t.Fatalf("wait for registry: %v", err)
	}
}

// syncRegistry flushes LSP notifications sent before the call and waits until
// the registry worker has processed all queued jobs.
func syncRegistry(
	t *testing.T,
	h *servertest.Harness,
	registry *workspace.QueuedRegistry,
	uri lsp.DocumentURI,
) {
	t.Helper()
	_ = completionItems(t, h, uri, 0, 0)
	waitForRegistryIdle(t, registry)
}

func waitForWorkspaceIndex(t *testing.T, registry *workspace.QueuedRegistry) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for len(registry.Schemas()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the workspace index")
		}
		time.Sleep(time.Millisecond)
	}
	waitForRegistryIdle(t, registry)
}

func completionItems(t *testing.T, h *servertest.Harness, uri lsp.DocumentURI, line, char int) []lsp.CompletionItem {
	t.Helper()
	raw, err := h.Call("textDocument/completion", &lsp.CompletionParams{
		TextDocument: lsp.TextDocumentIdentifier{URI: uri},
		Position:     lsp.Position{Line: line, Character: char},
	})
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Items json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("unmarshal completion response: %v", err)
	}
	if len(envelope.Items) == 0 || string(envelope.Items) == "null" {
		t.Fatalf("completion items must be a JSON array, got %s", raw)
	}
	var list lsp.CompletionList
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("unmarshal completion list: %v", err)
	}
	return list.Items
}

func labelsOf(items []lsp.CompletionItem) []string {
	res := make([]string, len(items))
	for i, item := range items {
		res[i] = item.Label
	}
	return res
}
