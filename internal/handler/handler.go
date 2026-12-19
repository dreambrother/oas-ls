package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/dreambrother/oas-ls/internal/feature"
	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/textpos"
	"github.com/dreambrother/oas-ls/internal/workspace"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
	"github.com/owenrumney/go-lsp/server"
)

const reindexDelay = time.Second * 2
const watchedFilesRegisterId = "oas-ls-watched-files"
const watcherRequestTimeout = 5 * time.Second

type SchemaRegistry interface {
	Index(context.Context, workspace.Scope)
	Reindex(context.Context, workspace.Scope, string, string)
	ReindexFile(context.Context, workspace.Scope, string)
	Remove(context.Context, string)
	Find(string, string) (workspace.Schema, bool)
	Schemas() []workspace.Schema
}

type Debouncer interface {
	Debounce(string, time.Duration, func())
	Stop()
	Cancel(string)
}

type Handler struct {
	documents      *document.Store
	log            *slog.Logger
	schemaRegistry SchemaRegistry
	debouncer      Debouncer
	docMu          sync.Mutex // orders document changes, debounced reindex and root changes
	scopeMu        sync.RWMutex
	scope          workspace.Scope
	client         *server.Client
	clientCaps     lsp.ClientCapabilities
	clientInfo     *lsp.ClientInfo
	watcherMu      sync.Mutex
	watcherSeq     int
	watcherIDs     []string
}

func NewHandler(
	log *slog.Logger,
	schemaRegistry SchemaRegistry,
	store *document.Store,
	debouncer Debouncer,
) *Handler {
	return &Handler{
		documents:      store,
		log:            log,
		schemaRegistry: schemaRegistry,
		debouncer:      debouncer,
	}
}

func (h *Handler) Initialize(ctx context.Context, params *lsp.InitializeParams) (*lsp.InitializeResult, error) {
	encoding := textpos.PositionEncoding

	roots := workspaceRoots(ctx, h.log, params)
	opts := h.parseOptions(ctx, params)
	h.scopeMu.Lock()
	h.scope = workspace.NewScope(roots, opts.ExcludeDirs)
	h.scopeMu.Unlock()
	h.clientCaps = params.Capabilities
	h.clientInfo = params.ClientInfo

	return &lsp.InitializeResult{
		Capabilities: lsp.ServerCapabilities{
			PositionEncoding: &encoding,
			CompletionProvider: &lsp.CompletionOptions{
				TriggerCharacters: []string{`"`, `'`, `#`, `/`},
			},
		},
		ServerInfo: &lsp.ServerInfo{Name: "oas-ls", Version: "0.1.0"},
	}, nil
}

func (h *Handler) currentScope() workspace.Scope {
	h.scopeMu.RLock()
	defer h.scopeMu.RUnlock()
	return h.scope
}

// Invoked by go-lsp
func (h *Handler) SetClient(c *server.Client) {
	h.client = c
}

func workspaceRoots(ctx context.Context, log *slog.Logger, params *lsp.InitializeParams) []string {
	switch {
	case len(params.WorkspaceFolders) > 0:
		return workspaceFolderPaths(ctx, log, params.WorkspaceFolders)
	case params.RootURI != nil:
		return workspaceFolderPaths(ctx, log, []lsp.WorkspaceFolder{{URI: *params.RootURI}})
	case params.RootPath != nil:
		return workspaceFolderPaths(ctx, log, []lsp.WorkspaceFolder{{URI: file.ToDocumentURI(*params.RootPath)}})
	default:
		log.DebugContext(ctx, "no workspace folders; starting without workspace index")
		return nil
	}
}

func workspaceFolderPaths(ctx context.Context, log *slog.Logger, folders []lsp.WorkspaceFolder) []string {
	roots := make([]string, 0, len(folders))
	for _, folder := range folders {
		folderPath, err := file.ToPath(folder.URI)
		if err != nil {
			log.WarnContext(ctx, "skip workspace folder", "folder", folder.URI, "error", err)
			continue
		}
		roots = append(roots, folderPath)
	}
	return roots
}

func (h *Handler) parseOptions(ctx context.Context, params *lsp.InitializeParams) InitOptions {
	var opts InitOptions
	if params.InitializationOptions != nil {
		err := json.Unmarshal(params.InitializationOptions, &opts)
		if err != nil {
			h.log.ErrorContext(ctx, "can't read InitializationOptions", "error", err)
		}
	}

	var dropped []string
	opts.ExcludeDirs, dropped = workspace.CleanExcludeDirs(opts.ExcludeDirs)
	for _, d := range dropped {
		h.log.WarnContext(ctx, "skip exclude dir that is not inside a workspace folder", "dir", d)
	}
	return opts
}

func (h *Handler) Initialized(ctx context.Context) {
	if caps, err := json.Marshal(h.clientCaps); err != nil {
		h.log.WarnContext(ctx, "can't marshal client capabilities", "error", err)
	} else {
		h.log.DebugContext(ctx, "client capabilities", "capabilities", string(caps))
	}

	if h.client == nil {
		h.log.ErrorContext(ctx, "client wasn't set")
	}

	supportWatchFiles := h.client != nil && h.supportsDynamicWatchedFiles()
	var clientName string
	var clientVersion string
	if h.clientInfo != nil {
		clientName = h.clientInfo.Name
		clientVersion = h.clientInfo.Version
	}
	h.log.InfoContext(ctx,
		"client connected",
		"name", clientName,
		"version", clientVersion,
		"dynamicWatchedFiles", supportWatchFiles,
	)

	if supportWatchFiles {
		go h.syncWatchers(ctx)
	} else {
		h.log.WarnContext(ctx, "client does not support dynamic watched-file registration; index may go stale")
	}

	h.schemaRegistry.Index(ctx, h.currentScope())
}

func (h *Handler) supportsDynamicWatchedFiles() bool {
	ws := h.clientCaps.Workspace
	return ws != nil &&
		ws.DidChangeWatchedFiles != nil &&
		ws.DidChangeWatchedFiles.DynamicRegistration != nil &&
		*ws.DidChangeWatchedFiles.DynamicRegistration
}

func (h *Handler) syncWatchers(ctx context.Context) {
	if h.client == nil || !h.supportsDynamicWatchedFiles() {
		return
	}

	h.watcherMu.Lock()
	defer h.watcherMu.Unlock()

	if err := h.replaceWatchers(ctx, h.currentScope().Roots()); err != nil {
		h.log.WarnContext(ctx, "can't register watchers", "error", err)
	}
}

func (h *Handler) replaceWatchers(ctx context.Context, roots []string) error {
	var newID string
	if len(roots) > 0 {
		kind := lsp.WatchCreate | lsp.WatchChange | lsp.WatchDelete
		watchers := make([]lsp.FileSystemWatcher, 0, len(roots))
		for _, root := range roots {
			watchers = append(watchers, lsp.FileSystemWatcher{
				GlobPattern: filepath.ToSlash(filepath.Join(root, "**/*.{yaml,yml,YAML,YML}")),
				Kind:        &kind,
			})
		}

		opts, err := json.Marshal(lsp.DidChangeWatchedFilesRegistrationOptions{Watchers: watchers})
		if err != nil {
			return err
		}

		h.watcherSeq++
		id := watchedFilesRegisterId
		if h.watcherSeq > 1 {
			id = fmt.Sprintf("%s-%d", watchedFilesRegisterId, h.watcherSeq)
		}

		reqCtx, cancel := context.WithTimeout(ctx, watcherRequestTimeout)
		err = h.client.RegisterCapability(reqCtx, &lsp.RegistrationParams{
			Registrations: []lsp.Registration{{
				ID:              id,
				Method:          "workspace/didChangeWatchedFiles",
				RegisterOptions: opts,
			}},
		})
		cancel()
		if err != nil {
			return err
		}
		newID = id
	}

	// Unregister previous registrations only after the new one is active so
	// file events are not lost during re-registration.
	remaining := make([]string, 0, len(h.watcherIDs)+1)
	for _, id := range h.watcherIDs {
		reqCtx, cancel := context.WithTimeout(ctx, watcherRequestTimeout)
		err := h.client.UnregisterCapability(reqCtx, &lsp.UnregistrationParams{
			Unregisterations: []lsp.Unregistration{{
				ID:     id,
				Method: "workspace/didChangeWatchedFiles",
			}},
		})
		cancel()
		if err != nil {
			h.log.WarnContext(ctx, "can't unregister watchers", "id", id, "error", err)
			remaining = append(remaining, id)
		}
	}
	if newID != "" {
		remaining = append(remaining, newID)
	}
	h.watcherIDs = remaining
	return nil
}

func (h *Handler) DidChangeWorkspaceFolders(ctx context.Context, params *lsp.DidChangeWorkspaceFoldersParams) error {
	if params == nil {
		return nil
	}

	added := workspace.CanonicalRoots(workspaceFolderPaths(ctx, h.log, params.Event.Added))
	removed := workspace.CanonicalRoots(workspaceFolderPaths(ctx, h.log, params.Event.Removed))

	h.docMu.Lock()
	defer h.docMu.Unlock()
	h.scopeMu.Lock()
	oldScope := h.scope
	oldRoots := oldScope.Roots()
	nextRoots := applyRootChanges(oldRoots, added, removed)
	if slices.Equal(nextRoots, oldRoots) {
		h.scopeMu.Unlock()
		return nil
	}
	newScope := workspace.NewScope(nextRoots, oldScope.ExcludeDirs())
	if len(nextRoots) == 0 {
		newScope = workspace.NewStrictScope(nextRoots, oldScope.ExcludeDirs())
	}
	h.scope = newScope
	// Index and Reindex are queued in order; open document buffers are applied
	// after the workspace rescan.
	h.schemaRegistry.Index(ctx, newScope)
	h.reindexOpenDocuments(ctx, newScope)
	h.scopeMu.Unlock()

	h.log.InfoContext(ctx, "workspace folders changed", "roots", nextRoots)

	go h.syncWatchers(ctx)
	return nil
}

func applyRootChanges(current, added, removed []string) []string {
	removedSet := make(map[string]bool, len(removed))
	for _, root := range removed {
		removedSet[root] = true
	}

	present := make(map[string]bool, len(current)+len(added))
	roots := make([]string, 0, len(current)+len(added))
	for _, root := range current {
		if removedSet[root] || present[root] {
			continue
		}
		present[root] = true
		roots = append(roots, root)
	}
	for _, root := range added {
		if present[root] {
			continue
		}
		present[root] = true
		roots = append(roots, root)
	}
	return roots
}

func (h *Handler) reindexOpenDocuments(ctx context.Context, scope workspace.Scope) {
	for _, uri := range h.documents.URIs() {
		path, err := file.ToPath(uri)
		if err != nil {
			continue
		}
		text, ok := h.documents.Text(uri)
		if !ok {
			continue
		}
		h.schemaRegistry.Reindex(ctx, scope, path, text)
	}
}

func (h *Handler) DidOpen(ctx context.Context, params *lsp.DidOpenTextDocumentParams) error {
	h.docMu.Lock()
	defer h.docMu.Unlock()

	doc, err := h.documents.Open(params)
	if err != nil {
		return err
	}

	path, err := file.ToPath(params.TextDocument.URI)
	if err != nil {
		h.log.ErrorContext(ctx, "Can't parse file path", "doc", params.TextDocument.URI, "error", err)
		return nil
	}

	h.schemaRegistry.Reindex(ctx, h.currentScope(), path, doc.Text())
	return nil
}

func (h *Handler) DidChange(ctx context.Context, params *lsp.DidChangeTextDocumentParams) error {
	h.docMu.Lock()
	_, err := h.documents.Change(params)
	h.docMu.Unlock()
	if err != nil {
		return err
	}

	uri := params.TextDocument.URI
	h.debouncer.Debounce(string(uri), reindexDelay, func() {
		h.docMu.Lock()
		defer h.docMu.Unlock()

		path, err := file.ToPath(uri)
		if err != nil {
			h.log.ErrorContext(ctx, "Can't parse file path", "doc", uri, "error", err)
			return
		}

		// Read the current text on fire: the document may have changed or been
		// closed since the debounce was scheduled.
		text, ok := h.documents.Text(uri)
		if !ok {
			return
		}
		h.scopeMu.RLock()
		defer h.scopeMu.RUnlock()
		h.schemaRegistry.Reindex(ctx, h.scope, path, text)
	})

	return nil
}

func (h *Handler) DidClose(ctx context.Context, params *lsp.DidCloseTextDocumentParams) error {
	h.docMu.Lock()
	defer h.docMu.Unlock()

	h.documents.Close(params)

	uri := params.TextDocument.URI
	h.debouncer.Cancel(string(uri))
	path, err := file.ToPath(uri)
	if err != nil {
		h.log.ErrorContext(ctx, "Can't parse file path", "doc", uri, "error", err)
		return nil
	}
	h.schemaRegistry.ReindexFile(ctx, h.currentScope(), path)

	return nil
}

func (h *Handler) DidSave(ctx context.Context, params *lsp.DidSaveTextDocumentParams) error {
	h.docMu.Lock()
	defer h.docMu.Unlock()

	uri := params.TextDocument.URI
	h.debouncer.Cancel(string(uri))

	path, err := file.ToPath(uri)
	if err != nil {
		h.log.ErrorContext(ctx, "Can't parse file path", "doc", uri, "error", err)
		return nil
	}

	// The open buffer is the text the user sees and the content just saved.
	text, ok := h.documents.Text(uri)
	if !ok {
		if params.Text == nil {
			return nil
		}
		text = *params.Text
	}
	h.schemaRegistry.Reindex(ctx, h.currentScope(), path, text)

	return nil
}

func (h *Handler) Shutdown(_ context.Context) error {
	h.debouncer.Stop()
	return nil
}

func (h *Handler) DefinitionLinks(ctx context.Context, params *lsp.DefinitionParams) ([]lsp.LocationLink, error) {
	doc, ok := h.documents.Get(params.TextDocument.URI)
	if !ok {
		return nil, fmt.Errorf("document not found: %s", params.TextDocument.URI)
	}
	log := h.log.With("operation", "definition")
	return feature.Definition(ctx, log, doc, params, h.schemaRegistry)
}

func (h *Handler) Completion(ctx context.Context, params *lsp.CompletionParams) (*lsp.CompletionList, error) {
	log := h.log.With("operation", "completion")
	doc, ok := h.documents.Get(params.TextDocument.URI)
	if !ok {
		log.DebugContext(ctx, "document not found", "doc", params.TextDocument.URI)
		return &lsp.CompletionList{Items: []lsp.CompletionItem{}}, nil
	}
	return feature.Completion(ctx, log, doc, params, h.schemaRegistry.Schemas()), nil
}

func (h *Handler) DidChangeWatchedFiles(ctx context.Context, params *lsp.DidChangeWatchedFilesParams) error {
	scope := h.currentScope()
	for _, c := range params.Changes {
		path, err := file.ToPath(c.URI)
		if err != nil {
			h.log.ErrorContext(ctx, "Can't parse file path", "doc", c.URI, "error", err)
			continue
		}

		// opened doc changes are indexed in DidChange
		if _, ok := h.documents.Get(c.URI); ok {
			continue
		}

		if c.Type == lsp.FileDeleted {
			h.schemaRegistry.Remove(ctx, path)
		} else {
			h.schemaRegistry.ReindexFile(ctx, scope, path)
		}
	}
	return nil
}
