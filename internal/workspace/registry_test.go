package workspace

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	fileutil "github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/testutil"
	"gopkg.in/yaml.v3"
)

func waitForRegistry(t *testing.T, registry *QueuedRegistry) {
	t.Helper()
	if err := registry.Wait(t.Context()); err != nil {
		t.Fatalf("wait for registry: %v", err)
	}
}

func TestIndex(t *testing.T) {
	log := testutil.NewLogger(t)
	registry := NewRegistry(
		log,
		newFS(t),
	)

	registry.Index(
		t.Context(),
		NewScope(
			[]string{
				testutil.LoadTestDir(t, "ws1"),
				testutil.LoadTestDir(t, "ws2"),
			},
			nil,
		),
	)

	if !containsTestdataType("ws1/components.yaml#/First", registry.Schemas()) {
		t.Errorf("%v doesn't contain 'First'", registry.Schemas())
	}
	if !containsTestdataType("ws1/components.yaml#/Second", registry.Schemas()) {
		t.Errorf("%v doesn't contain 'Second'", registry.Schemas())
	}
	if !containsTestdataType("ws1/components.yaml#/Third", registry.Schemas()) {
		t.Errorf("%v doesn't contain 'Third'", registry.Schemas())
	}
	if !containsTestdataType("ws1/components.yaml#/ComplexFirst", registry.Schemas()) {
		t.Errorf("%v doesn't contain 'ComplexFirst'", registry.Schemas())
	}
	if !containsTestdataType("ws1/components.yaml#/ComplexSecond", registry.Schemas()) {
		t.Errorf("%v doesn't contain 'ComplexSecond'", registry.Schemas())
	}
	if !containsTestdataType("ws1/components.yaml#/ComplexThird", registry.Schemas()) {
		t.Errorf("%v doesn't contain 'ComplexThird'", registry.Schemas())
	}
	if !containsTestdataType("ws1/components.yaml#/Alias", registry.Schemas()) {
		t.Errorf("%v doesn't contain '$ref' alias", registry.Schemas())
	}
	if containsTestdataType("ws1/components.yaml#/NotType", registry.Schemas()) {
		t.Errorf("%v contains a mapping whose value looks like a type keyword", registry.Schemas())
	}
	if !containsTestdataType("ws2/internal/search.yaml#/components/schemas/SearchRequest", registry.Schemas()) {
		t.Errorf("%v doesn't contain 'SearchRequest'", registry.Schemas())
	}
	if !containsTestdataType("ws2/internal/search.yaml#/components/schemas/SearchResult", registry.Schemas()) {
		t.Errorf("%v doesn't contain 'SearchResult'", registry.Schemas())
	}
	// schemas must contain only schemas
	if containsTestdataType("ws2/internal/search.yaml#/components/responses/SomeResponse", registry.Schemas()) {
		t.Errorf("%v contains type from 'responses/'", registry.Schemas())
	}
}

func TestIndex_CorrectSchemaStruct(t *testing.T) {
	log := testutil.NewLogger(t)
	registry := NewRegistry(
		log,
		newFS(t),
	)

	registry.Index(
		t.Context(),
		NewScope(
			[]string{
				testutil.LoadTestDir(t, "ws2"),
			},
			nil,
		),
	)

	expectedPointer := "components/schemas/SearchRequest"
	schema, ok := getSchema(canonicalType("ws2/internal/search.yaml#/"+expectedPointer), registry.Schemas())

	if !ok {
		t.Fatal("expected type not found: ", expectedPointer)
	}
	expectedFile := fileutil.CanonicalPath(filepath.Join(testutil.LoadTestDir(t, "ws2"), "internal", "search.yaml"))
	if schema.File != expectedFile {
		t.Errorf("expected File: %q, but was: %q", expectedFile, schema.File)
	}
	if expected := "SearchRequest"; schema.Name != expected {
		t.Errorf("expected Name: %q, but was: %q", expected, schema.Name)
	}
	if expected := expectedPointer; schema.Pointer != expected {
		t.Errorf("expected Pointer: %q, but was: %q", expected, schema.Pointer)
	}
	if expected := 21; schema.Line != expected {
		t.Errorf("expected Line: %d, but was: %d", expected, schema.Line)
	}
	if expected := 4; schema.Character != expected {
		t.Errorf("expected Character: %d, but was: %d", expected, schema.Character)
	}
	if expected := 17; schema.EndCharacter != expected {
		t.Errorf("expected EndCharacter: %d, but was: %d", expected, schema.EndCharacter)
	}
}

func TestFind(t *testing.T) {
	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	root := testutil.LoadTestDir(t, "ws2")
	registry.Index(t.Context(), NewScope([]string{root}, nil))
	path := filepath.Join(root, "internal", "search.yaml")

	schema, ok := registry.Find(path, "components/schemas/SearchRequest")
	if !ok {
		t.Fatal("expected schema to be found")
	}
	if schema.Name != "SearchRequest" {
		t.Errorf("Name = %q, want %q", schema.Name, "SearchRequest")
	}
	if want := fileutil.CanonicalPath(path); schema.File != want {
		t.Errorf("File = %q, want %q", schema.File, want)
	}
	if schema.Line != 21 || schema.Character != 4 {
		t.Errorf("position = (%d, %d), want (21, 4)", schema.Line, schema.Character)
	}

	if _, ok := registry.Find(path, "components/schemas/Missing"); ok {
		t.Error("unexpected schema for an unknown pointer")
	}
	if _, ok := registry.Find(filepath.Join(root, "api.yaml"), "First"); ok {
		t.Error("unexpected schema in a file without schemas")
	}
}

func TestFind_CanonicalizesPath(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	if err := os.WriteFile(filepath.Join(root, "components.yaml"), []byte("First:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	alias := filepath.Join(fileutil.CanonicalDir(t.TempDir()), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	registry.Index(t.Context(), NewScope([]string{root}, nil))

	schema, ok := registry.Find(filepath.Join(alias, "components.yaml"), "First")
	if !ok {
		t.Fatal("expected schema to be found through a symlinked path")
	}
	if want := filepath.Join(root, "components.yaml"); schema.File != want {
		t.Errorf("File = %q, want %q", schema.File, want)
	}
}

func TestIndex_SchemaPositions(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	src := "components:\n" +
		"  schemas:\n" +
		"    Foo:\n" +
		"      type: object\n" +
		"    Ёж:\n" +
		"      type: object\n" +
		"    'Bar':\n" +
		"      type: object\n" +
		"    \"a\\\"b\":\n" +
		"      type: object\n" +
		"    😀:\n" +
		"      type: object\n" +
		"    a/b:\n" +
		"      type: object\n" +
		"    'it''s':\n" +
		"      type: object\n" +
		"    a~b:\n" +
		"      type: object\n"
	if err := os.WriteFile(filepath.Join(root, "components.yaml"), []byte(src), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	registry.Index(t.Context(), NewScope([]string{root}, nil))

	tests := []struct {
		pointer      string
		name         string
		line         int
		character    int
		endCharacter int
	}{
		{pointer: "components/schemas/Foo", name: "Foo", line: 2, character: 4, endCharacter: 7},
		{pointer: "components/schemas/Ёж", name: "Ёж", line: 4, character: 4, endCharacter: 6},
		{pointer: "components/schemas/Bar", name: "Bar", line: 6, character: 5, endCharacter: 8},
		{pointer: "components/schemas/a\"b", name: `a"b`, line: 8, character: 5, endCharacter: 9},
		{pointer: "components/schemas/😀", name: "😀", line: 10, character: 4, endCharacter: 6},
		{pointer: "components/schemas/a~1b", name: "a/b", line: 12, character: 4, endCharacter: 7},
		{pointer: "components/schemas/it's", name: "it's", line: 14, character: 5, endCharacter: 10},
		{pointer: "components/schemas/a~0b", name: "a~b", line: 16, character: 4, endCharacter: 7},
	}
	path := filepath.Join(root, "components.yaml")
	for _, tt := range tests {
		schema, ok := registry.Find(path, tt.pointer)
		if !ok {
			t.Fatalf("schema %q not found", tt.pointer)
		}
		if schema.Name != tt.name {
			t.Errorf("%s: Name = %q, want %q", tt.pointer, schema.Name, tt.name)
		}
		if schema.Line != tt.line {
			t.Errorf("%s: Line = %d, want %d", tt.pointer, schema.Line, tt.line)
		}
		if schema.Character != tt.character {
			t.Errorf("%s: Character = %d, want %d", tt.pointer, schema.Character, tt.character)
		}
		if schema.EndCharacter != tt.endCharacter {
			t.Errorf("%s: EndCharacter = %d, want %d", tt.pointer, schema.EndCharacter, tt.endCharacter)
		}
	}

	// A slash in a schema key is escaped in the pointer, so a pointer that
	// denotes a nested path must not match it.
	if _, ok := registry.Find(path, "components/schemas/a/b"); ok {
		t.Error("unescaped slash pointer matched a schema key")
	}
	if _, ok := registry.Find(path, "components/schemas/a~b"); ok {
		t.Error("unescaped tilde pointer matched a schema key")
	}
}

// TestRegistry_Index_ManyFiles indexes enough files to be split
// into chunks across several workers, and checks that nothing is lost.
func TestIndex_ManyFiles(t *testing.T) {
	filesCount := 1000
	schemasByFiles := make(map[string][]string, filesCount)
	for i := range filesCount {
		file := "f-" + strconv.Itoa(i)
		schemas := make([]string, rand.IntN(10)+1)
		for j := range schemas {
			schemas[j] = "File" + strconv.Itoa(i) + "Type" + strconv.Itoa(j)
		}
		schemasByFiles[file] = schemas
	}
	source := testutil.FakeFileSource{
		SchemasByFiles: schemasByFiles,
	}
	registry := NewRegistry(
		testutil.NewLogger(t),
		&source,
	)

	registry.Index(t.Context(), NewScope(nil, nil))

	for file, schemas := range schemasByFiles {
		for _, typ := range schemas {
			if s, ok := getSchema(fileutil.CanonicalPath(file)+"#/"+typ, registry.Schemas()); !ok || typ != s.Name {
				t.Errorf("type %s in file %s not found", typ, file)
			}
		}
	}
}

func TestIndex_SkipsUnindexableFiles(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	writeFile := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	writeFile("valid.yaml", "Foo:\n  type: object\n")
	// a sequence root is valid YAML but not an OpenAPI document
	writeFile("sequence.yaml", "- type: object\n- type: object\n")
	// not parseable at all
	writeFile("broken.yaml", "foo: [unclosed\n")

	log := testutil.NewLogger(t)
	registry := NewRegistry(log, newFS(t))
	registry.Index(t.Context(), NewScope([]string{root}, nil))

	if len(registry.Schemas()) != 1 {
		t.Fatalf("expected only the valid file to be indexed, got %v", registry.Schemas())
	}
	wantKey := filepath.Join(root, "valid.yaml") + "#/Foo"
	if !containsType(wantKey, registry.Schemas()) {
		t.Errorf("%q not found in %v", wantKey, registry.Schemas())
	}
}

// errReadWorkspace returns one file that always fails to read.
type errReadWorkspace struct{}

func (errReadWorkspace) IndexableFiles(context.Context, []string, []string) []string {
	return []string{"/virtual/broken.yaml"}
}

func (errReadWorkspace) ReadFile(string) ([]byte, error) {
	return nil, errors.New("read failed")
}

func TestIndex_SkipsUnreadableFile(t *testing.T) {
	registry := NewRegistry(testutil.NewLogger(t), errReadWorkspace{})

	registry.Index(t.Context(), NewScope(nil, nil))

	if len(registry.Schemas()) != 0 {
		t.Errorf("expected no schemas after a read error, got %v", registry.Schemas())
	}
}

func TestIndex_StopsOnCancelledContext(t *testing.T) {
	schemasByFiles := make(map[string][]string, 100)
	for i := range 100 {
		schemasByFiles["f-"+strconv.Itoa(i)] = []string{"Type" + strconv.Itoa(i)}
	}
	registry := NewRegistry(
		testutil.NewLogger(t),
		&testutil.FakeFileSource{SchemasByFiles: schemasByFiles},
	)

	registry.Index(t.Context(), NewScope(nil, nil))
	before := len(registry.Schemas())
	if before == 0 {
		t.Fatal("initial index is empty")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	registry.Index(ctx, NewScope(nil, nil))

	if got := len(registry.Schemas()); got != before {
		t.Fatalf("cancelled scan changed schemas count: got %d, want %d", got, before)
	}
}

// panickingReadFileSource panics inside a collector goroutine, not in the
// worker goroutine itself.
type panickingReadFileSource struct{}

func (panickingReadFileSource) IndexableFiles(context.Context, []string, []string) []string {
	return []string{"/virtual/boom.yaml"}
}

func (panickingReadFileSource) ReadFile(string) ([]byte, error) {
	panic("read boom")
}

func TestIndex_RecoversPanicInCollector(t *testing.T) {
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	registry := NewRegistry(log, panickingReadFileSource{})
	scope := NewScope(nil, nil)

	registry.Index(t.Context(), scope)
	registry.Reindex(t.Context(), scope, "/virtual/after.yaml", "After:\n  type: object\n")

	if !strings.Contains(logs.String(), "panic during workspace indexing") {
		t.Fatal("collector panic was not logged")
	}
	after := fileutil.CanonicalPath("/virtual/after.yaml")
	if !containsType(after+"#/After", registry.Schemas()) {
		t.Fatalf("worker did not continue after collector panic: %v", registry.Schemas())
	}
}

// blockingFileSource blocks IndexableFiles until release is closed.
type blockingFileSource struct {
	testutil.FakeFileSource
	release <-chan struct{}
}

func (s *blockingFileSource) IndexableFiles(ctx context.Context, roots, excludeDirs []string) []string {
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil
	}
	return s.FakeFileSource.IndexableFiles(ctx, roots, excludeDirs)
}

func TestIndex_DoesNotBlockAndIndexesInBackground(t *testing.T) {
	release := make(chan struct{})
	source := &blockingFileSource{
		SchemasByFiles: map[string][]string{
			"/virtual/components.yaml": {"First", "Second"},
		},
		release: release,
	}
	registry := NewQueuedRegistry(NewRegistry(testutil.NewLogger(t), source))

	returned := make(chan struct{})
	go func() {
		defer close(returned)
		registry.Index(t.Context(), NewScope(nil, nil))
	}()

	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("Index() blocked on the workspace scan")
	}

	// The scan is still blocked, so nothing has been committed yet.
	if schemas := registry.Schemas(); len(schemas) != 0 {
		t.Fatalf("schemas = %v while the scan is blocked, want none", schemas)
	}

	close(release)
	waitForRegistry(t, registry)

	wantFile := fileutil.CanonicalPath("/virtual/components.yaml")
	schemas := registry.Schemas()
	if !containsType(wantFile+"#/First", schemas) || !containsType(wantFile+"#/Second", schemas) {
		t.Fatalf("unexpected schemas: %v", schemas)
	}
}

// panickingFileSource fails the scan in a place that is not protected by the
// normal error handling, so Index must contain it.
type panickingFileSource struct{}

func (panickingFileSource) IndexableFiles(context.Context, []string, []string) []string {
	panic("boom")
}

func (panickingFileSource) ReadFile(string) ([]byte, error) {
	return nil, os.ErrNotExist
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestIndex_RecoversPanic(t *testing.T) {
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	registry := NewQueuedRegistry(NewRegistry(log, panickingFileSource{}))

	registry.Index(t.Context(), NewScope(nil, nil))
	waitForRegistry(t, registry)

	if !strings.Contains(logs.String(), "panic during registry job") {
		t.Fatal("panic was not logged")
	}

	if schemas := registry.Schemas(); len(schemas) != 0 {
		t.Fatalf("schemas = %v after a panic, want none", schemas)
	}
}

func TestReindex_EmptyIndex(t *testing.T) {
	log := testutil.NewLogger(t)
	registry := NewRegistry(
		log,
		newFS(t),
	)

	registry.Reindex(
		t.Context(),
		NewScope(nil, nil),
		"test.yaml",
		"Foo:\n  type: object\n",
	)

	wantKey := fileutil.CanonicalPath("test.yaml") + "#/Foo"
	if !containsType(wantKey, registry.Schemas()) {
		t.Errorf("%v doesn't contain %q", registry.Schemas(), wantKey)
	}
}

func TestReindex_EmptyIndex_UnparsableFile(t *testing.T) {
	log := testutil.NewLogger(t)
	registry := NewRegistry(
		log,
		newFS(t),
	)

	registry.Reindex(
		t.Context(),
		NewScope(nil, nil),
		"test.yaml",
		"Foo:\ntype\n",
	)

	wantKey := fileutil.CanonicalPath("test.yaml") + "#/Foo"
	if containsType(wantKey, registry.Schemas()) {
		t.Errorf("%v contains unparsable type", registry.Schemas())
	}
}

func TestReindex_PrefilledIndex(t *testing.T) {
	log := testutil.NewLogger(t)
	registry := NewRegistry(
		log,
		newFS(t),
	)
	scope := NewScope([]string{testutil.LoadTestDir(t, "ws1")}, nil)
	registry.Index(t.Context(), scope)

	fullPath, _ := filepath.Abs(filepath.Join("./testdata/", "ws1/components.yaml"))
	registry.Reindex(
		t.Context(),
		scope,
		fullPath,
		"Foo:\n  type: object\n",
	)

	if containsTestdataType("ws1/components.yaml#/First", registry.Schemas()) {
		t.Errorf("%v contains rewritten 'First'", registry.Schemas())
	}
	if !containsTestdataType("ws1/components.yaml#/Foo", registry.Schemas()) {
		t.Errorf("%v must contain 'Foo'", registry.Schemas())
	}
}

func TestReindex_PrefilledIndex_UnparsableFile(t *testing.T) {
	log := testutil.NewLogger(t)
	registry := NewRegistry(
		log,
		newFS(t),
	)
	scope := NewScope([]string{testutil.LoadTestDir(t, "ws1")}, nil)
	registry.Index(t.Context(), scope)

	fullPath, _ := filepath.Abs(filepath.Join("./testdata/", "ws1/components.yaml"))
	registry.Reindex(
		t.Context(),
		scope,
		fullPath,
		"Foo:\ntype\n",
	)

	if !containsTestdataType("ws1/components.yaml#/First", registry.Schemas()) {
		t.Errorf("%v must contain 'First'", registry.Schemas())
	}
}

// A file that fails to parse temporarily (for example, mid-edit or during a
// non-atomic write) keeps its last valid schemas instead of dropping them.
func TestReindexFile_PrefilledIndex_UnparsableFile(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	path := filepath.Join(root, "components.yaml")
	if err := os.WriteFile(path, []byte("First:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{root}, nil)
	registry.Index(t.Context(), scope)
	if !containsType(path+"#/First", registry.Schemas()) {
		t.Fatalf("%v must contain 'First'", registry.Schemas())
	}

	if err := os.WriteFile(path, []byte("Foo:\ntype\n"), 0o644); err != nil {
		t.Fatalf("rewrite %s: %v", path, err)
	}
	registry.ReindexFile(t.Context(), scope, path)

	if !containsType(path+"#/First", registry.Schemas()) {
		t.Errorf("previous schemas must be kept when the file can't be parsed: %v", registry.Schemas())
	}
}

func TestReindex_SkipsExcludedDirs(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{root}, []string{"vendor", "internal/generated"})
	registry.Index(t.Context(), scope)

	for _, path := range []string{
		filepath.Join(root, "vendor", "schema.yaml"),
		filepath.Join(root, "internal", "generated", "schema.yaml"),
	} {
		registry.Reindex(t.Context(), scope, path, "Excluded:\n  type: object\n")
	}
	if got := registry.Schemas(); len(got) != 0 {
		t.Fatalf("excluded files were indexed: %v", got)
	}

	included := filepath.Join(root, "schema.yaml")
	registry.Reindex(t.Context(), scope, included, "Included:\n  type: object\n")
	if !containsType(included+"#/Included", registry.Schemas()) {
		t.Errorf("%q was not indexed", included+"#/Included")
	}
}

func TestReindex_DoesNotExcludeSimilarPrefix(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{root}, []string{"vendor"})
	registry.Index(t.Context(), scope)

	path := filepath.Join(root, "vendor2", "schema.yaml")
	registry.Reindex(t.Context(), scope, path, "Included:\n  type: object\n")
	if !containsType(path+"#/Included", registry.Schemas()) {
		t.Errorf("%q was not indexed", path+"#/Included")
	}
}

func TestReindex_SkipsUnsupportedExtension(t *testing.T) {
	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	root := fileutil.CanonicalDir(t.TempDir())
	scope := NewScope(nil, nil)

	for _, name := range []string{"schema.json", "schema.txt", "schema"} {
		registry.Reindex(t.Context(), scope, filepath.Join(root, name), "Foo:\n  type: object\n")
	}
	if got := registry.Schemas(); len(got) != 0 {
		t.Fatalf("files with unsupported extensions were indexed: %v", got)
	}
}

func TestReindexFile_EmptyIndex(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	path := filepath.Join(root, "test.yaml")
	if err := os.WriteFile(path, []byte("Foo:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	registry.ReindexFile(t.Context(), NewScope(nil, nil), path)

	if !containsType(path+"#/Foo", registry.Schemas()) {
		t.Errorf("%v doesn't contain %q", registry.Schemas(), path+"#/Foo")
	}
}

func TestReindexFile_EmptyIndex_UnparsableFile(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	path := filepath.Join(root, "test.yaml")
	if err := os.WriteFile(path, []byte("Foo:\ntype\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	registry.ReindexFile(t.Context(), NewScope(nil, nil), path)

	if containsType(path+"#/Foo", registry.Schemas()) {
		t.Errorf("%v contains unparsable type", registry.Schemas())
	}
}

func TestReindexFile_PrefilledIndex(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	path := filepath.Join(root, "components.yaml")
	if err := os.WriteFile(path, []byte("First:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{root}, nil)
	registry.Index(t.Context(), scope)
	if !containsType(path+"#/First", registry.Schemas()) {
		t.Fatalf("%v must contain 'First'", registry.Schemas())
	}

	if err := os.WriteFile(path, []byte("Foo:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("rewrite %s: %v", path, err)
	}
	registry.ReindexFile(t.Context(), scope, path)

	if containsType(path+"#/First", registry.Schemas()) {
		t.Errorf("%v contains rewritten 'First'", registry.Schemas())
	}
	if !containsType(path+"#/Foo", registry.Schemas()) {
		t.Errorf("%v must contain 'Foo'", registry.Schemas())
	}
}

func TestReindexFile_PrefilledIndex_FileWasRemoved(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	path := filepath.Join(root, "components.yaml")
	if err := os.WriteFile(path, []byte("First:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{root}, nil)
	registry.Index(t.Context(), scope)
	if !containsType(path+"#/First", registry.Schemas()) {
		t.Fatalf("%v must contain 'First'", registry.Schemas())
	}

	if err := os.Remove(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
	registry.ReindexFile(t.Context(), scope, path)

	if containsType(path+"#/First", registry.Schemas()) {
		t.Errorf("%v contains rewritten 'First'", registry.Schemas())
	}
}

func TestReindex_SkipsFilesOutsideWorkspace(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	outsideRoot := fileutil.CanonicalDir(t.TempDir())
	path := filepath.Join(outsideRoot, "schema.yaml")
	if err := os.WriteFile(path, []byte("DiskOnly:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{root}, nil)

	registry.Reindex(t.Context(), scope, path, "BufferOnly:\n  type: object\n")
	registry.ReindexFile(t.Context(), scope, path)

	if got := registry.Schemas(); len(got) != 0 {
		t.Fatalf("files outside workspace roots were indexed: %v", got)
	}
}

func TestIndex_CanonicalizesSymlinkedParent(t *testing.T) {
	base := fileutil.CanonicalDir(t.TempDir())
	realDir := filepath.Join(base, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", realDir, err)
	}
	canonicalPath := filepath.Join(realDir, "components.yaml")
	if err := os.WriteFile(canonicalPath, []byte("First:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", canonicalPath, err)
	}

	alias := filepath.Join(base, "alias")
	if err := os.Symlink(realDir, alias); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}
	aliasPath := filepath.Join(alias, "components.yaml")

	source := &testutil.FakeFileSource{SchemasByFiles: map[string][]string{
		aliasPath: {"First"},
	}}
	registry := NewRegistry(testutil.NewLogger(t), source)
	registry.Index(t.Context(), NewScope([]string{base}, nil))

	schemas := registry.Schemas()
	if len(schemas) != 1 {
		t.Fatalf("expected 1 schema, got %v", schemas)
	}
	if !containsType(canonicalPath+"#/First", schemas) {
		t.Errorf("%v must store the schema under the canonical path %q", schemas, canonicalPath)
	}
}

func TestReindexFile_SkipsExcludedDirs(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{root}, []string{"vendor", "internal/generated"})

	for _, rel := range []string{
		filepath.Join("vendor", "schema.yaml"),
		filepath.Join("internal", "generated", "schema.yaml"),
	} {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte("Excluded:\n  type: object\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		registry.ReindexFile(t.Context(), scope, path)
	}
	if got := registry.Schemas(); len(got) != 0 {
		t.Fatalf("excluded files were indexed: %v", got)
	}

	included := filepath.Join(root, "schema.yaml")
	if err := os.WriteFile(included, []byte("Included:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", included, err)
	}
	registry.ReindexFile(t.Context(), scope, included)
	if !containsType(included+"#/Included", registry.Schemas()) {
		t.Errorf("%q was not indexed", included+"#/Included")
	}
}

func TestReindexFile_SkipsUnreadableFile(t *testing.T) {
	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	path := filepath.Join(fileutil.CanonicalDir(t.TempDir()), "missing.yaml")

	registry.ReindexFile(t.Context(), NewScope(nil, nil), path)

	if got := registry.Schemas(); len(got) != 0 {
		t.Errorf("expected no schemas after a read error, got %v", got)
	}
}

func TestReindex_ReplacesFileOpenedViaSymlinkedRoot(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	path := filepath.Join(root, "components.yaml")
	if err := os.WriteFile(path, []byte("First:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	alias := filepath.Join(fileutil.CanonicalDir(t.TempDir()), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{root}, nil)
	registry.Index(t.Context(), scope)
	if !containsType(path+"#/First", registry.Schemas()) {
		t.Fatalf("%v must contain 'First'", registry.Schemas())
	}

	registry.Reindex(
		t.Context(),
		scope,
		filepath.Join(alias, "components.yaml"),
		"Foo:\n  type: object\n",
	)

	schemas := registry.Schemas()
	if len(schemas) != 1 {
		t.Fatalf("expected 1 schema after reindex via symlink, got %v", schemas)
	}
	if !containsType(path+"#/Foo", schemas) {
		t.Errorf("%v must contain 'Foo'", schemas)
	}
	if containsType(path+"#/First", schemas) {
		t.Errorf("%v must not contain rewritten 'First'", schemas)
	}
}

func TestReindexFile_RemovesFileOpenedViaSymlinkedRoot(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	path := filepath.Join(root, "components.yaml")
	if err := os.WriteFile(path, []byte("First:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	alias := filepath.Join(fileutil.CanonicalDir(t.TempDir()), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{root}, nil)
	registry.Index(t.Context(), scope)
	if !containsType(path+"#/First", registry.Schemas()) {
		t.Fatalf("%v must contain 'First'", registry.Schemas())
	}

	if err := os.Remove(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
	registry.ReindexFile(t.Context(), scope, filepath.Join(alias, "components.yaml"))

	if containsType(path+"#/First", registry.Schemas()) {
		t.Errorf("%v must not contain 'First' after the file was removed", registry.Schemas())
	}
}

func containsTestdataType(typeName string, schemas []Schema) bool {
	return containsType(canonicalType(typeName), schemas)
}

func canonicalType(typeName string) string {
	fullPath, _ := filepath.Abs(filepath.Join("./testdata/", typeName))
	return fileutil.CanonicalPath(fullPath)
}

func containsType(typeName string, schemas []Schema) bool {
	_, ok := getSchema(typeName, schemas)
	return ok
}

func getSchema(typeName string, schemas []Schema) (Schema, bool) {
	for _, s := range schemas {
		if s.File+"#/"+s.Pointer == typeName {
			return s, true
		}
	}
	return Schema{}, false
}

func TestIsSchema(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want bool
	}{
		{name: "type key", src: "Foo:\n  type: object\n", want: true},
		{name: "description before type", src: "Foo:\n  description: hello\n  type: object\n", want: true},
		{name: "allOf", src: "Foo:\n  allOf:\n    - $ref: '#/Bar'\n", want: true},
		{name: "oneOf", src: "Foo:\n  oneOf:\n    - $ref: '#/Bar'\n", want: true},
		{name: "anyOf", src: "Foo:\n  anyOf:\n    - $ref: '#/Bar'\n", want: true},
		{name: "$ref alias", src: "Foo:\n  $ref: '#/Bar'\n", want: true},
		{name: "keyword as value", src: "Foo:\n  description: type\n", want: false},
		{name: "other keyword as value", src: "Foo:\n  title: allOf\n", want: false},
		{name: "scalar", src: "Foo: bar\n", want: false},
		{name: "sequence", src: "Foo:\n  - bar\n", want: false},
		{name: "empty mapping", src: "Foo: {}\n", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(tt.src), &doc); err != nil {
				t.Fatalf("unmarshal %q: %v", tt.src, err)
			}
			if got := isSchema(doc.Content[0].Content[1]); got != tt.want {
				t.Errorf("isSchema(%q) = %v, want %v", tt.src, got, tt.want)
			}
		})
	}
}

func TestRemove(t *testing.T) {
	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{
		testutil.LoadTestDir(t, "ws1"),
		testutil.LoadTestDir(t, "ws2"),
	}, nil)
	registry.Index(t.Context(), scope)

	if !containsTestdataType("ws1/components.yaml#/First", registry.Schemas()) {
		t.Fatalf("%v must contain 'First'", registry.Schemas())
	}

	registry.Remove(
		t.Context(),
		filepath.Join(testutil.LoadTestDir(t, "ws1"), "components.yaml"),
	)

	schemas := registry.Schemas()
	if containsTestdataType("ws1/components.yaml#/First", schemas) {
		t.Errorf("%v contains removed 'First'", schemas)
	}
	// schemas from the other files must survive
	if !containsTestdataType("ws2/internal/search.yaml#/components/schemas/SearchRequest", schemas) {
		t.Errorf("%v must still contain 'SearchRequest'", schemas)
	}

	// removing a path that was never indexed must be a no-op
	registry.Remove(t.Context(), filepath.Join(fileutil.CanonicalDir(t.TempDir()), "missing.yaml"))
	if got := registry.Schemas(); len(got) != len(schemas) {
		t.Errorf("removing an unknown path changed schemas: %v", got)
	}
}

func TestRemove_RemovesFileOpenedViaSymlinkedRoot(t *testing.T) {
	root := fileutil.CanonicalDir(t.TempDir())
	path := filepath.Join(root, "components.yaml")
	if err := os.WriteFile(path, []byte("First:\n  type: object\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	alias := filepath.Join(fileutil.CanonicalDir(t.TempDir()), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	registry := NewRegistry(testutil.NewLogger(t), newFS(t))
	scope := NewScope([]string{root}, nil)
	registry.Index(t.Context(), scope)
	if !containsType(path+"#/First", registry.Schemas()) {
		t.Fatalf("%v must contain 'First'", registry.Schemas())
	}

	registry.Remove(t.Context(), filepath.Join(alias, "components.yaml"))

	if containsType(path+"#/First", registry.Schemas()) {
		t.Errorf("%v must not contain 'First' after remove", registry.Schemas())
	}
}
