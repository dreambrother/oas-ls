package workspace

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	fileutil "github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/testutil"
)

// gatedFileSource blocks the workspace scan until release and closes started
// once the scan begins.
type gatedFileSource struct {
	testutil.FakeFileSource
	started chan struct{}
	release chan struct{}
}

func (s *gatedFileSource) IndexableFiles(ctx context.Context, roots, excludeDirs []string) []string {
	close(s.started)
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil
	}
	return s.FakeFileSource.IndexableFiles(ctx, roots, excludeDirs)
}

// snapshotFileSource serves the workspace scan a frozen snapshot of file
// contents while direct ReadFile calls (ReindexFile) see live contents. This
// keeps a scan that started before a change stale, exposing lost updates.
type snapshotFileSource struct {
	scanFiles map[string][]string
	liveFiles map[string][]string
	started   chan struct{}
	release   chan struct{}

	mu       sync.Mutex
	scanning bool
	scanLeft int
}

func (s *snapshotFileSource) IndexableFiles(ctx context.Context, _ []string, _ []string) []string {
	close(s.started)
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil
	}

	s.mu.Lock()
	s.scanning = true
	s.scanLeft = len(s.scanFiles)
	s.mu.Unlock()

	files := make([]string, 0, len(s.scanFiles))
	for path := range s.scanFiles {
		files = append(files, path)
	}
	return files
}

func (s *snapshotFileSource) ReadFile(path string) ([]byte, error) {
	s.mu.Lock()
	files := s.liveFiles
	if s.scanning {
		files = s.scanFiles
		if _, ok := s.scanFiles[path]; ok {
			s.scanLeft--
			if s.scanLeft <= 0 {
				s.scanning = false
			}
		}
	}
	s.mu.Unlock()

	fake := testutil.FakeFileSource{SchemasByFiles: files}
	return fake.ReadFile(path)
}

// panickingAfterReleaseSource lets a test queue changes and only then
// fail the workspace scan.
type panickingAfterReleaseSource struct {
	started chan struct{}
	release chan struct{}
}

func (s *panickingAfterReleaseSource) IndexableFiles(ctx context.Context, _ []string, _ []string) []string {
	close(s.started)
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil
	}
	panic("boom")
}

func (s *panickingAfterReleaseSource) ReadFile(string) ([]byte, error) {
	return nil, os.ErrNotExist
}

func waitForSignal(t *testing.T, ch <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal(message)
	}
}

func TestIndex_ReindexDuringIndexIsPreserved(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	// Reindex replaces an indexed file and adds a new one while the scan is
	// still running.
	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "Buffer:\n  type: object\n")
	registry.Reindex(t.Context(), scope, "/virtual/opened.yaml", "Opened:\n  type: object\n")
	close(source.release)
	waitForRegistry(t, registry)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	opened := fileutil.CanonicalPath("/virtual/opened.yaml")
	schemas := registry.Schemas()
	if !containsType(components+"#/Buffer", schemas) ||
		containsType(components+"#/Disk", schemas) ||
		!containsType(opened+"#/Opened", schemas) {
		t.Fatalf("unexpected schemas: %v", schemas)
	}
}

func TestIndex_ReindexClearsFileDuringIndex(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
			"/virtual/kept.yaml":       {"Kept"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	// A valid mapping without schemas removes the file's previous entries.
	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "foo: bar\n")
	close(source.release)
	waitForRegistry(t, registry)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	kept := fileutil.CanonicalPath("/virtual/kept.yaml")
	schemas := registry.Schemas()
	if !containsType(kept+"#/Kept", schemas) || containsType(components+"#/Disk", schemas) {
		t.Fatalf("unexpected schemas: %v", schemas)
	}
}

func TestIndex_UnparsableReindexDuringIndexKeepsScannedSchemas(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "Broken:\ntype\n")
	close(source.release)
	waitForRegistry(t, registry)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	schemas := registry.Schemas()
	if !containsType(components+"#/Disk", schemas) {
		t.Fatalf("scanned schemas were lost: %v", schemas)
	}
	if containsType(components+"#/Broken", schemas) {
		t.Errorf("unparsable buffer was indexed: %v", schemas)
	}
}

func TestIndex_UnparsableReindexKeepsPreviousBuffer(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "Buffer:\n  type: object\n")
	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "Broken:\ntype\n")
	close(source.release)
	waitForRegistry(t, registry)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	schemas := registry.Schemas()
	if !containsType(components+"#/Buffer", schemas) || containsType(components+"#/Disk", schemas) {
		t.Fatalf("unexpected schemas: %v", schemas)
	}
}

func TestIndex_RemoveDuringIndexIsPreserved(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/removed.yaml": {"Removed"},
			"/virtual/kept.yaml":    {"Kept"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.Remove(t.Context(), "/virtual/removed.yaml")
	close(source.release)
	waitForRegistry(t, registry)

	removed := fileutil.CanonicalPath("/virtual/removed.yaml")
	kept := fileutil.CanonicalPath("/virtual/kept.yaml")
	schemas := registry.Schemas()
	if !containsType(kept+"#/Kept", schemas) || containsType(removed+"#/Removed", schemas) {
		t.Fatalf("unexpected schemas: %v", schemas)
	}
}

func TestIndex_RemoveThenReindexDuringIndexUsesLastWrite(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
			"/virtual/kept.yaml":       {"Kept"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.Remove(t.Context(), "/virtual/components.yaml")
	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "Buffer:\n  type: object\n")
	close(source.release)
	waitForRegistry(t, registry)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	kept := fileutil.CanonicalPath("/virtual/kept.yaml")
	schemas := registry.Schemas()
	if !containsType(kept+"#/Kept", schemas) ||
		!containsType(components+"#/Buffer", schemas) ||
		containsType(components+"#/Disk", schemas) {
		t.Fatalf("unexpected schemas: %v", schemas)
	}
}

func TestIndex_ReindexFileDuringIndexIsPreserved(t *testing.T) {
	source := &snapshotFileSource{
		scanFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
			"/virtual/kept.yaml":       {"Kept"},
		},
		liveFiles: map[string][]string{
			"/virtual/components.yaml": {"Updated"},
			"/virtual/kept.yaml":       {"Kept"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.ReindexFile(t.Context(), scope, "/virtual/components.yaml")
	close(source.release)
	waitForRegistry(t, registry)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	kept := fileutil.CanonicalPath("/virtual/kept.yaml")
	schemas := registry.Schemas()
	if !containsType(kept+"#/Kept", schemas) ||
		!containsType(components+"#/Updated", schemas) ||
		containsType(components+"#/Disk", schemas) {
		t.Fatalf("unexpected schemas: %v", schemas)
	}
}

func TestIndex_ReindexFileRemovalDuringIndexIsPreserved(t *testing.T) {
	source := &snapshotFileSource{
		scanFiles: map[string][]string{
			"/virtual/removed.yaml": {"Removed"},
			"/virtual/kept.yaml":    {"Kept"},
		},
		liveFiles: map[string][]string{
			"/virtual/kept.yaml": {"Kept"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.ReindexFile(t.Context(), scope, "/virtual/removed.yaml")
	close(source.release)
	waitForRegistry(t, registry)

	removed := fileutil.CanonicalPath("/virtual/removed.yaml")
	kept := fileutil.CanonicalPath("/virtual/kept.yaml")
	schemas := registry.Schemas()
	if !containsType(kept+"#/Kept", schemas) || containsType(removed+"#/Removed", schemas) {
		t.Fatalf("unexpected schemas: %v", schemas)
	}
}

func TestIndex_PanicKeepsWorkerAlive(t *testing.T) {
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	source := &panickingAfterReleaseSource{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewQueuedRegistry(NewRegistry(log, source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")
	registry.Reindex(t.Context(), scope, "/virtual/opened.yaml", "Opened:\n  type: object\n")
	close(source.release)
	waitForRegistry(t, registry)

	if !strings.Contains(logs.String(), "panic during registry job") {
		t.Fatal("panic was not logged")
	}

	// Updates queued after the failed scan must still be applied, and later
	// operations must continue to work.
	opened := fileutil.CanonicalPath("/virtual/opened.yaml")
	if !containsType(opened+"#/Opened", registry.Schemas()) {
		t.Fatalf("update was lost after panic: %v", registry.Schemas())
	}
	registry.Reindex(t.Context(), scope, "/virtual/after.yaml", "After:\n  type: object\n")
	waitForRegistry(t, registry)
	after := fileutil.CanonicalPath("/virtual/after.yaml")
	if !containsType(after+"#/After", registry.Schemas()) {
		t.Fatalf("reindex after panic was not visible: %v", registry.Schemas())
	}
}

func TestIndex_ConcurrentUpdatesDuringIndex(t *testing.T) {
	const filesCount = 50

	files := make(map[string][]string, filesCount)
	for i := range filesCount {
		files["/virtual/f-"+strconv.Itoa(i)+".yaml"] = []string{"Disk" + strconv.Itoa(i)}
	}
	source := &gatedFileSource{
		SchemasByFiles: files,
		started:        make(chan struct{}),
		release:        make(chan struct{}),
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	var wg sync.WaitGroup
	for i := range filesCount {
		wg.Go(func() {
			path := "/virtual/f-" + strconv.Itoa(i) + ".yaml"
			registry.Reindex(t.Context(), scope, path, "Buffer"+strconv.Itoa(i)+":\n  type: object\n")
		})
	}
	wg.Wait()
	close(source.release)
	waitForRegistry(t, registry)

	schemas := registry.Schemas()
	if len(schemas) != filesCount {
		t.Fatalf("unexpected schemas count: %v", schemas)
	}
	for i := range filesCount {
		path := fileutil.CanonicalPath("/virtual/f-" + strconv.Itoa(i) + ".yaml")
		if !containsType(path+"#/Buffer"+strconv.Itoa(i), schemas) {
			t.Fatalf("missing buffer schema for %s: %v", path, schemas)
		}
	}
}
