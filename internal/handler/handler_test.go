package handler

import (
	"context"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/dreambrother/oas-ls/internal/workspace"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/servertest"
)

type FakeSchemaRegistry struct {
	schemas    []workspace.Schema
	IndexScope workspace.Scope
	indexed    bool
	indexCalls int
}

func (reg *FakeSchemaRegistry) Index(_ context.Context, scope workspace.Scope) {
	reg.IndexScope = scope
	reg.indexed = true
	reg.indexCalls++
}

func (reg *FakeSchemaRegistry) Schemas() []workspace.Schema {
	return reg.schemas
}

func (reg *FakeSchemaRegistry) Find(path, pointer string) (workspace.Schema, bool) {
	for _, schema := range reg.schemas {
		if schema.File == path && schema.Pointer == pointer {
			return schema, true
		}
	}
	return workspace.Schema{}, false
}

func (ref *FakeSchemaRegistry) Reindex(_ context.Context, _ workspace.Scope, _ string, _ string) {
}

func (ref *FakeSchemaRegistry) ReindexFile(_ context.Context, _ workspace.Scope, _ string) {
}

func (ref *FakeSchemaRegistry) Remove(_ context.Context, _ string) {}

type ImmediateDebouncer struct {
}

func (d *ImmediateDebouncer) Debounce(key string, duration time.Duration, f func()) {
	f()
}

func (d *ImmediateDebouncer) Stop() {}

func (d *ImmediateDebouncer) Cancel(string) {}

func newTestServer(t *testing.T, opts ...servertest.Option) *servertest.Harness {
	return newTestServerWithRegistry(t, &FakeSchemaRegistry{}, opts...)
}

func newTestServerWithRegistry(t *testing.T, registry SchemaRegistry, opts ...servertest.Option) *servertest.Harness {
	t.Helper()

	h := NewHandler(testutil.NewLogger(t), registry, document.NewStore(), &ImmediateDebouncer{})
	harness := servertest.New(t, h, opts...)

	// servertest has no API for custom notification handlers; in production
	// the initialized notification is registered in main. Call the same method
	// directly to exercise the post-initialize path.
	h.Initialized(t.Context())

	return harness
}

// recordingRegistry remembers the text of the last Reindex call per file and
// which files were reindexed from disk via ReindexFile.
type recordingRegistry struct {
	mu             sync.Mutex
	reindexed      map[string]string
	reindexedFiles map[string]bool
	removedFiles   map[string]bool
}

func (reg *recordingRegistry) Index(context.Context, workspace.Scope) {}

func (reg *recordingRegistry) Schemas() []workspace.Schema { return nil }

func (reg *recordingRegistry) Find(string, string) (workspace.Schema, bool) {
	return workspace.Schema{}, false
}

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

func (reg *recordingRegistry) Remove(_ context.Context, path string) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if reg.removedFiles == nil {
		reg.removedFiles = make(map[string]bool)
	}
	reg.removedFiles[path] = true
}

// reindexedText returns the text last recorded for path by Reindex.
func (reg *recordingRegistry) reindexedText(path string) (string, bool) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	text, ok := reg.reindexed[path]
	return text, ok
}

// reindexedTexts returns a copy of all texts recorded by Reindex.
func (reg *recordingRegistry) reindexedTexts() map[string]string {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	out := make(map[string]string, len(reg.reindexed))
	maps.Copy(out, reg.reindexed)
	return out
}

// reindexedFromDisk reports whether ReindexFile was called for path.
func (reg *recordingRegistry) reindexedFromDisk(path string) bool {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	return reg.reindexedFiles[path]
}

// diskReindexCount returns the number of files passed to ReindexFile.
func (reg *recordingRegistry) diskReindexCount() int {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	return len(reg.reindexedFiles)
}

func (reg *recordingRegistry) removed(path string) bool {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	return reg.removedFiles[path]
}
