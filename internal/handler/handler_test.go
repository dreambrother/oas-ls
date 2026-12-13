package handler

import (
	"context"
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
}

func (reg *FakeSchemaRegistry) IndexAsync(_ context.Context, scope workspace.Scope) {
	reg.IndexScope = scope
	reg.indexed = true
}

func (reg *FakeSchemaRegistry) Schemas() []workspace.Schema {
	return reg.schemas
}

func (ref *FakeSchemaRegistry) Reindex(_ context.Context, _ workspace.Scope, _ string, _ string) {
}

func (ref *FakeSchemaRegistry) ReindexFile(_ context.Context, _ workspace.Scope, _ string) {
}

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
