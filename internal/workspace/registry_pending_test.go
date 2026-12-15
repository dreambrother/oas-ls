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
	}
	s.mu.Unlock()

	fake := testutil.FakeFileSource{SchemasByFiles: files}
	return fake.ReadFile(path)
}

// panickingAfterReleaseSource lets a test make pending changes and only then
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

func TestIndexAsync_ReindexDuringIndexIsPreserved(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewRegistry(testutil.NewLogger(t), source)
	scope := NewScope(nil, nil)

	registry.IndexAsync(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	// Reindex replaces an indexed file and adds a new one while the scan is
	// still running.
	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "Buffer:\n  type: object\n")
	registry.Reindex(t.Context(), scope, "/virtual/opened.yaml", "Opened:\n  type: object\n")
	close(source.release)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	opened := fileutil.CanonicalPath("/virtual/opened.yaml")
	eventually(t, func() bool {
		schemas := registry.Schemas()
		return containsType(components+"#/Buffer", schemas) &&
			!containsType(components+"#/Disk", schemas) &&
			containsType(opened+"#/Opened", schemas)
	})
}

func TestIndexAsync_ReindexClearsFileDuringIndex(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
			"/virtual/kept.yaml":       {"Kept"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewRegistry(testutil.NewLogger(t), source)
	scope := NewScope(nil, nil)

	registry.IndexAsync(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	// A valid mapping without schemas removes the file's previous entries.
	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "foo: bar\n")
	close(source.release)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	kept := fileutil.CanonicalPath("/virtual/kept.yaml")
	eventually(t, func() bool {
		schemas := registry.Schemas()
		return containsType(kept+"#/Kept", schemas) &&
			!containsType(components+"#/Disk", schemas)
	})
}

func TestIndexAsync_UnparsableReindexDuringIndexKeepsScannedSchemas(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewRegistry(testutil.NewLogger(t), source)
	scope := NewScope(nil, nil)

	registry.IndexAsync(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "Broken:\ntype\n")
	close(source.release)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	eventually(t, func() bool {
		return containsType(components+"#/Disk", registry.Schemas())
	})
	if containsType(components+"#/Broken", registry.Schemas()) {
		t.Errorf("unparsable buffer was indexed: %v", registry.Schemas())
	}
}

func TestIndexAsync_UnparsableReindexKeepsPendingChange(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewRegistry(testutil.NewLogger(t), source)
	scope := NewScope(nil, nil)

	registry.IndexAsync(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "Buffer:\n  type: object\n")
	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "Broken:\ntype\n")
	close(source.release)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	eventually(t, func() bool {
		schemas := registry.Schemas()
		return containsType(components+"#/Buffer", schemas) &&
			!containsType(components+"#/Disk", schemas)
	})
}

func TestIndexAsync_RemoveDuringIndexIsPreserved(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/removed.yaml": {"Removed"},
			"/virtual/kept.yaml":    {"Kept"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewRegistry(testutil.NewLogger(t), source)
	scope := NewScope(nil, nil)

	registry.IndexAsync(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.Remove(t.Context(), "/virtual/removed.yaml")
	close(source.release)

	removed := fileutil.CanonicalPath("/virtual/removed.yaml")
	kept := fileutil.CanonicalPath("/virtual/kept.yaml")
	eventually(t, func() bool {
		schemas := registry.Schemas()
		return containsType(kept+"#/Kept", schemas) &&
			!containsType(removed+"#/Removed", schemas)
	})
}

func TestIndexAsync_RemoveThenReindexDuringIndexUsesLastWrite(t *testing.T) {
	source := &gatedFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"Disk"},
			"/virtual/kept.yaml":       {"Kept"},
		},
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewRegistry(testutil.NewLogger(t), source)
	scope := NewScope(nil, nil)

	registry.IndexAsync(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.Remove(t.Context(), "/virtual/components.yaml")
	registry.Reindex(t.Context(), scope, "/virtual/components.yaml", "Buffer:\n  type: object\n")
	close(source.release)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	kept := fileutil.CanonicalPath("/virtual/kept.yaml")
	eventually(t, func() bool {
		schemas := registry.Schemas()
		return containsType(kept+"#/Kept", schemas) &&
			containsType(components+"#/Buffer", schemas) &&
			!containsType(components+"#/Disk", schemas)
	})
}

func TestIndexAsync_ReindexFileDuringIndexIsPreserved(t *testing.T) {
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
	registry := NewRegistry(testutil.NewLogger(t), source)
	scope := NewScope(nil, nil)

	registry.IndexAsync(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.ReindexFile(t.Context(), scope, "/virtual/components.yaml")
	close(source.release)

	components := fileutil.CanonicalPath("/virtual/components.yaml")
	kept := fileutil.CanonicalPath("/virtual/kept.yaml")
	eventually(t, func() bool {
		schemas := registry.Schemas()
		return containsType(kept+"#/Kept", schemas) &&
			containsType(components+"#/Updated", schemas) &&
			!containsType(components+"#/Disk", schemas)
	})
}

func TestIndexAsync_ReindexFileRemovalDuringIndexIsPreserved(t *testing.T) {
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
	registry := NewRegistry(testutil.NewLogger(t), source)
	scope := NewScope(nil, nil)

	registry.IndexAsync(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")

	registry.ReindexFile(t.Context(), scope, "/virtual/removed.yaml")
	close(source.release)

	removed := fileutil.CanonicalPath("/virtual/removed.yaml")
	kept := fileutil.CanonicalPath("/virtual/kept.yaml")
	eventually(t, func() bool {
		schemas := registry.Schemas()
		return containsType(kept+"#/Kept", schemas) &&
			!containsType(removed+"#/Removed", schemas)
	})
}

func TestIndexAsync_PanicClearsPendingState(t *testing.T) {
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	source := &panickingAfterReleaseSource{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	registry := NewRegistry(log, source)
	scope := NewScope(nil, nil)

	registry.IndexAsync(t.Context(), scope)
	waitForSignal(t, source.started, "workspace scan did not start")
	registry.Reindex(t.Context(), scope, "/virtual/opened.yaml", "Opened:\n  type: object\n")
	close(source.release)

	eventually(t, func() bool {
		return strings.Contains(logs.String(), "panic during workspace indexing")
	})

	// Pending changes must survive the failed scan, and pending state must not
	// stay stuck, otherwise every later update is written to a map that is
	// never committed.
	opened := fileutil.CanonicalPath("/virtual/opened.yaml")
	if !containsType(opened+"#/Opened", registry.Schemas()) {
		t.Fatalf("pending change was lost after panic: %v", registry.Schemas())
	}
	registry.Reindex(t.Context(), scope, "/virtual/after.yaml", "After:\n  type: object\n")
	after := fileutil.CanonicalPath("/virtual/after.yaml")
	if !containsType(after+"#/After", registry.Schemas()) {
		t.Fatalf("reindex after panic was not visible: %v", registry.Schemas())
	}
}

func TestIndexAsync_ConcurrentPendingUpdatesDuringIndex(t *testing.T) {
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
	registry := NewRegistry(testutil.NewLogger(t), source)
	scope := NewScope(nil, nil)

	registry.IndexAsync(t.Context(), scope)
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

	eventually(t, func() bool {
		schemas := registry.Schemas()
		if len(schemas) != filesCount {
			return false
		}
		for i := range filesCount {
			path := fileutil.CanonicalPath("/virtual/f-" + strconv.Itoa(i) + ".yaml")
			if !containsType(path+"#/Buffer"+strconv.Itoa(i), schemas) {
				return false
			}
		}
		return true
	})
}
