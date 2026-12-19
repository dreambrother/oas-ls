package workspace

import (
	"testing"

	fileutil "github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/testutil"
)

func TestQueuedScansRunInOrder(t *testing.T) {
	release := make(chan struct{})
	source := &blockingFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/schema.yaml": {"Disk"},
		},
		release: release,
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	// This update happens before the second scan is scheduled, so the second
	// scan's disk state is newer and must win.
	registry.Reindex(t.Context(), scope, "/virtual/schema.yaml", "Buffer:\n  type: object\n")
	registry.Index(t.Context(), scope)
	close(release)
	waitForRegistry(t, registry)

	path := fileutil.CanonicalPath("/virtual/schema.yaml")
	schemas := registry.Schemas()
	if !containsType(path+"#/Disk", schemas) {
		t.Errorf("newer scan result is missing: %v", schemas)
	}
	if containsType(path+"#/Buffer", schemas) {
		t.Errorf("older update overrode the newer scan: %v", schemas)
	}
}

func TestQueuedScansPreserveNewerUpdate(t *testing.T) {
	release := make(chan struct{})
	source := &blockingFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/schema.yaml": {"Disk"},
		},
		release: release,
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	registry.Index(t.Context(), scope)
	// The buffer update is newer than both queued scans, so it must survive.
	registry.Reindex(t.Context(), scope, "/virtual/schema.yaml", "Buffer:\n  type: object\n")
	close(release)
	waitForRegistry(t, registry)

	path := fileutil.CanonicalPath("/virtual/schema.yaml")
	schemas := registry.Schemas()
	if !containsType(path+"#/Buffer", schemas) {
		t.Errorf("newer update is missing: %v", schemas)
	}
	if containsType(path+"#/Disk", schemas) {
		t.Errorf("older scan result overrode the newer update: %v", schemas)
	}
}
