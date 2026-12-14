package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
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

type SchemaRegistry interface {
	IndexAsync(context.Context, workspace.Scope)
	Reindex(context.Context, workspace.Scope, string, string)
	ReindexFile(context.Context, workspace.Scope, string)
	Remove(context.Context, string)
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
	scope          workspace.Scope
	client         *server.Client
	clientCaps     lsp.ClientCapabilities
	clientInfo     *lsp.ClientInfo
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
	h.scope = workspace.NewScope(roots, opts.ExcludeDirs)
	h.clientCaps = params.Capabilities
	h.clientInfo = params.ClientInfo

	return &lsp.InitializeResult{
		Capabilities: lsp.ServerCapabilities{PositionEncoding: &encoding},
		ServerInfo:   &lsp.ServerInfo{Name: "oas-ls", Version: "0.1.0"},
	}, nil
}

// Invoked by go-lsp
func (h *Handler) SetClient(c *server.Client) {
	h.client = c
}

func workspaceRoots(ctx context.Context, log *slog.Logger, params *lsp.InitializeParams) []string {
	var rootsUris []lsp.DocumentURI
	switch {
	case len(params.WorkspaceFolders) > 0:
		rootsUris = make([]lsp.DocumentURI, len(params.WorkspaceFolders))
		for i := range rootsUris {
			rootsUris[i] = params.WorkspaceFolders[i].URI
		}
	case params.RootURI != nil:
		rootsUris = []lsp.DocumentURI{*params.RootURI}
	case params.RootPath != nil:
		rootsUris = []lsp.DocumentURI{file.ToDocumentURI(*params.RootPath)}
	default:
		log.DebugContext(ctx, "no workspace folders; starting without workspace index")
	}

	roots := make([]string, 0, len(rootsUris))
	for _, rootURI := range rootsUris {
		folderPath, err := file.ToPath(rootURI)
		if err != nil {
			log.WarnContext(ctx, "skip workspace folder", "folder", rootURI, "error", err)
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
		if err := h.registerWatchers(ctx); err != nil {
			h.log.WarnContext(ctx, "can't register watchers", "error", err)
		}
	} else {
		h.log.WarnContext(ctx, "client does not support dynamic watched-file registration; index may go stale")
	}

	h.schemaRegistry.IndexAsync(ctx, h.scope)
}

func (h *Handler) supportsDynamicWatchedFiles() bool {
	ws := h.clientCaps.Workspace
	return ws != nil &&
		ws.DidChangeWatchedFiles != nil &&
		ws.DidChangeWatchedFiles.DynamicRegistration != nil &&
		*ws.DidChangeWatchedFiles.DynamicRegistration
}

func (h *Handler) registerWatchers(ctx context.Context) error {
	if len(h.scope.Roots()) == 0 {
		return nil
	}

	kind := lsp.WatchCreate | lsp.WatchChange | lsp.WatchDelete
	watchers := make([]lsp.FileSystemWatcher, 0, len(h.scope.Roots()))
	for _, root := range h.scope.Roots() {
		watchers = append(watchers, lsp.FileSystemWatcher{
			GlobPattern: filepath.ToSlash(filepath.Join(root, "**/*.{yaml,yml,YAML,YML}")),
			Kind:        &kind,
		})
	}

	opts, err := json.Marshal(lsp.DidChangeWatchedFilesRegistrationOptions{Watchers: watchers})
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	return h.client.RegisterCapability(ctx, &lsp.RegistrationParams{
		Registrations: []lsp.Registration{{
			ID:              watchedFilesRegisterId,
			Method:          "workspace/didChangeWatchedFiles",
			RegisterOptions: opts,
		}},
	})
}

func (h *Handler) DidOpen(ctx context.Context, params *lsp.DidOpenTextDocumentParams) error {
	doc, err := h.documents.Open(params)
	if err != nil {
		return err
	}

	path, err := file.ToPath(params.TextDocument.URI)
	if err != nil {
		h.log.ErrorContext(ctx, "Can't parse file path", "doc", params.TextDocument.URI, "error", err)
		return nil
	}

	h.schemaRegistry.Reindex(ctx, h.scope, path, doc.Text())
	return nil
}

func (h *Handler) DidChange(ctx context.Context, params *lsp.DidChangeTextDocumentParams) error {
	if _, err := h.documents.Change(params); err != nil {
		return err
	}

	uri := params.TextDocument.URI
	h.debouncer.Debounce(string(uri), reindexDelay, func() {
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
		h.schemaRegistry.Reindex(ctx, h.scope, path, text)
	})

	return nil
}

func (h *Handler) DidClose(ctx context.Context, params *lsp.DidCloseTextDocumentParams) error {
	h.documents.Close(params)

	uri := params.TextDocument.URI
	h.debouncer.Cancel(string(uri))
	path, err := file.ToPath(uri)
	if err != nil {
		h.log.ErrorContext(ctx, "Can't parse file path", "doc", uri, "error", err)
		return nil
	}
	h.schemaRegistry.ReindexFile(ctx, h.scope, path)

	return nil
}

func (h *Handler) DidSave(ctx context.Context, params *lsp.DidSaveTextDocumentParams) error {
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
	h.schemaRegistry.Reindex(ctx, h.scope, path, text)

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
	return feature.Definition(ctx, log, doc, params, h.documents)
}

func (h *Handler) Completion(ctx context.Context, params *lsp.CompletionParams) (*lsp.CompletionList, error) {
	log := h.log.With("operation", "completion")
	return feature.Completion(ctx, log, params.TextDocument.URI, h.schemaRegistry.Schemas()), nil
}

func (h *Handler) DidChangeWatchedFiles(ctx context.Context, params *lsp.DidChangeWatchedFilesParams) error {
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
			h.schemaRegistry.ReindexFile(ctx, h.scope, path)
		}
	}
	return nil
}
