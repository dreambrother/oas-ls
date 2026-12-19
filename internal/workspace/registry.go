package workspace

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dreambrother/oas-ls/internal/file"
	"gopkg.in/yaml.v3"
)

type Schema struct {
	Name    string
	File    string
	Pointer string
	// Line, Character and EndCharacter describe the 0-based LSP range of the
	// schema key on a single line without YAML tags or anchors. Characters are
	// UTF-16 code unit offsets.
	Line         int
	Character    int
	EndCharacter int
}

type FileSource interface {
	// IndexableFiles returns the YAML files to index under roots, skipping
	// excludeDirs (relative to each root) and VCS metadata. It is best effort:
	// unreadable entries are logged and skipped.
	IndexableFiles(context.Context, []string, []string) []string
	ReadFile(string) ([]byte, error)
}

type Registry struct {
	schemasByFile map[string][]Schema
	log           *slog.Logger
	workspace     FileSource
	mu            sync.RWMutex // protects schemasByFile
}

func NewRegistry(log *slog.Logger, workspace FileSource) *Registry {
	return &Registry{
		schemasByFile: make(map[string][]Schema),
		log:           log,
		workspace:     workspace,
	}
}

// Find returns the indexed schema at pointer within file. The path is
// canonicalized the same way as index keys, so callers may pass either an
// absolute path or a path obtained from a workspace root or symlinked alias.
func (reg *Registry) Find(path, pointer string) (Schema, bool) {
	path = file.CanonicalPath(path)
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	for _, schema := range reg.schemasByFile[path] {
		if schema.Pointer == pointer {
			return schema, true
		}
	}
	return Schema{}, false
}

func (reg *Registry) Schemas() []Schema {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	res := make([]Schema, 0, reg.schemaCountLocked())
	for _, schemas := range reg.schemasByFile {
		res = append(res, schemas...)
	}
	return res
}

// schemaCountLocked returns the total number of schemas across all files.
// The caller must hold reg.mu.
func (reg *Registry) schemaCountLocked() int {
	count := 0
	for _, schemas := range reg.schemasByFile {
		count += len(schemas)
	}
	return count
}

// Index builds the schema index for the given scope. It is best effort:
// unreadable folders and files are logged and skipped.
func (reg *Registry) Index(ctx context.Context, scope Scope) {
	start := time.Now()
	toIndex := reg.workspace.IndexableFiles(ctx, scope.Roots(), scope.ExcludeDirs())
	log := reg.log.With("operation", "index")
	log.DebugContext(ctx, "start", "count", len(toIndex))

	schemas := reg.collectSchemas(ctx, log, toIndex)
	if ctx.Err() != nil {
		log.DebugContext(ctx, "skip commit for cancelled scan", "error", ctx.Err())
		return
	}
	reg.mu.Lock()
	// A full rescan replaces the map; files unreadable at scan time are
	// omitted until reindexed by a later event.
	reg.schemasByFile = schemas
	schemasCount := reg.schemaCountLocked()
	reg.mu.Unlock()

	log.DebugContext(ctx, "finish", "schemas count", schemasCount, "duration", time.Since(start))
}

func (reg *Registry) Reindex(ctx context.Context, scope Scope, path string, text string) {
	path = file.CanonicalPath(path)
	log := reg.log.With("operation", "reindex opened file", "file", path)
	if !scope.Indexable(path) {
		log.DebugContext(ctx, "skip file outside index scope")
		return
	}

	start := time.Now()
	log.DebugContext(ctx, "start")

	schemas, ok := collectSchemasFromBuf(ctx, log, path, []byte(text))
	if ok {
		reg.mu.Lock()
		reg.schemasByFile[path] = schemas
		reg.mu.Unlock()
	}

	log.DebugContext(ctx, "finish", "duration", time.Since(start))
}

func (reg *Registry) ReindexFile(ctx context.Context, scope Scope, path string) {
	path = file.CanonicalPath(path)
	log := reg.log.With("operation", "reindex file", "file", path)
	if !scope.Indexable(path) {
		log.DebugContext(ctx, "skip file outside index scope")
		return
	}

	start := time.Now()
	log.DebugContext(ctx, "start")

	schemas, ok := reg.collectSchemasFromFile(ctx, log, path)
	if ok {
		reg.mu.Lock()
		if len(schemas) == 0 {
			delete(reg.schemasByFile, path)
		} else {
			reg.schemasByFile[path] = schemas
		}
		reg.mu.Unlock()
	}

	log.DebugContext(ctx, "finish", "duration", time.Since(start))
}

func (reg *Registry) collectSchemas(
	ctx context.Context,
	log *slog.Logger,
	toIndex []string,
) map[string][]Schema {
	chunks := slices.Collect(slices.Chunk(toIndex, 50)) // TODO collect is not needed (numChunks := (len(s) + n - 1) / n)

	q := make(chan []string, len(chunks))
	res := make(chan map[string][]Schema)
	wg := &sync.WaitGroup{}
	wCount := min(len(chunks), max(1, runtime.NumCPU()/2))

	for range wCount {
		wg.Go(func() {
			for c := range q {
				reg.sendChunk(ctx, log, c, res)
			}
		})
	}

	go func() {
		wg.Wait()
		close(res)
	}()

	for _, c := range chunks {
		q <- c
	}
	close(q)

	schemasByFile := make(map[string][]Schema)
	for r := range res {
		maps.Copy(schemasByFile, r)
	}
	return schemasByFile
}

func (reg *Registry) sendChunk(
	ctx context.Context,
	log *slog.Logger,
	chunk []string,
	res chan<- map[string][]Schema,
) {
	defer func() {
		if r := recover(); r != nil {
			log.ErrorContext(ctx, "panic during workspace indexing", "panic", r)
		}
	}()
	select {
	case res <- reg.collectSchemasFromChunk(ctx, log, chunk):
	case <-ctx.Done():
	}
}

func (reg *Registry) collectSchemasFromChunk(
	ctx context.Context,
	log *slog.Logger,
	toIndex []string,
) map[string][]Schema {
	res := make(map[string][]Schema, len(toIndex))
	for _, f := range toIndex {
		schemas, ok := reg.collectSchemasFromFile(ctx, log, f)
		if !ok {
			continue
		}
		// Store under the canonical path so that Reindex/ReindexFile/Remove,
		// which canonicalize their input, address the same key.
		path := file.CanonicalPath(f)
		for i := range schemas {
			schemas[i].File = path
		}
		res[path] = schemas
	}
	return res
}

func (reg *Registry) collectSchemasFromFile(
	ctx context.Context,
	log *slog.Logger,
	path string,
) ([]Schema, bool) {
	data, err := reg.workspace.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, true
		} else {
			log.WarnContext(ctx, "can't read file", "file", path, "error", err)
			return nil, false
		}
	}
	schemas, ok := collectSchemasFromBuf(ctx, log, path, data)
	// TODO always update index when reading file?
	return schemas, ok
}

func collectSchemasFromBuf(
	ctx context.Context,
	log *slog.Logger,
	path string,
	buf []byte,
) ([]Schema, bool) {
	var doc yaml.Node
	if err := yaml.Unmarshal(buf, &doc); err != nil {
		log.DebugContext(ctx, "can't unmarshal file", "file", path, "error", err)
		// ok=false keeps the last good index entry: a buffer is routinely
		// invalid for a moment while the user edits it.
		return nil, false
	}
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		root := doc.Content[0]
		if root.Kind != yaml.MappingNode { // not OpenAPI YAML
			return nil, false
		}
		lines := strings.Split(string(buf), "\n")
		return collectSchemasFromNodes(doc.Content[0].Content, path, "", lines), true
	}

	return nil, false
}

func collectSchemasFromNodes(nodes []*yaml.Node, path string, prefix string, lines []string) []Schema {
	var res []Schema
	for i := 1; i+1 <= len(nodes); i += 2 {
		key := nodes[i-1]
		value := nodes[i]
		if isSchema(value) {
			line, character, endCharacter := keyPosition(key, lines)
			res = append(res, Schema{
				Name:         key.Value,
				File:         path,
				Pointer:      prefix + pointerToken(key.Value),
				Line:         line,
				Character:    character,
				EndCharacter: endCharacter,
			})
		}
		schemas, ok := componentSchemas(key, value)
		if ok {
			res = slices.AppendSeq(res, slices.Values(collectSchemasFromNodes(schemas, path, "components/schemas/", lines)))
		}
	}
	return res
}

// pointerToken escapes a key for a JSON Pointer token.
func pointerToken(key string) string {
	key = strings.ReplaceAll(key, "~", "~0")
	return strings.ReplaceAll(key, "/", "~1")
}

func isSchema(node *yaml.Node) bool {
	if node.Kind != yaml.MappingNode || len(node.Content) < 2 {
		return false
	}
	for i := 0; i < len(node.Content); i += 2 { // only keys, content is [key, value, ...]
		switch node.Content[i].Value {
		case "type", "allOf", "oneOf", "anyOf", "$ref":
			return true
		}
	}
	return false
}

func componentSchemas(key *yaml.Node, value *yaml.Node) ([]*yaml.Node, bool) {
	if key.Value != "components" || value.Kind != yaml.MappingNode {
		return nil, false
	}
	for i := 0; i+1 < len(value.Content); i += 2 {
		if value.Content[i].Value != "schemas" {
			continue
		}
		schemas := value.Content[i+1]
		if schemas.Kind != yaml.MappingNode {
			return nil, false
		}
		return schemas.Content, true
	}
	return nil, false
}

func (reg *Registry) Remove(ctx context.Context, path string) {
	start := time.Now()
	path = file.CanonicalPath(path)
	log := reg.log.With("operation", "remove file from index", "file", path)
	log.DebugContext(ctx, "start")
	reg.mu.Lock()
	delete(reg.schemasByFile, path)
	reg.mu.Unlock()
	log.DebugContext(ctx, "finish", "duration", time.Since(start))
}
