package main

import (
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"os"

	"github.com/dreambrother/oas-ls/internal/handler"
	"github.com/dreambrother/oas-ls/internal/workspace"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/server"
)

func main() {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel()}))
	registry := workspace.NewRegistry(logger, workspace.NewFS(logger))
	schemaRegistry := workspace.NewQueuedRegistry(registry)
	h := handler.NewHandler(logger, schemaRegistry, document.NewStore(), handler.NewTimerDebouncer())
	srv := server.NewServer(
		h,
		server.WithLogger(logger),
	)
	srv.HandleNotification("initialized", func(ctx context.Context, params json.RawMessage) error {
		h.Initialized(ctx)
		return nil
	})
	if err := srv.Run(ctx, server.RunStdio()); err != nil {
		log.Fatal(err)
	}
}

// logLevel reads OAS_LS_LOG_LEVEL and falls back to info. The standard slog
// names (debug, info, warn, error) are accepted in any case.
func logLevel() slog.Level {
	v := os.Getenv("OAS_LS_LOG_LEVEL")
	if v == "" {
		return slog.LevelInfo
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(v)); err != nil {
		return slog.LevelInfo // unknown value, keep the default
	}
	return level
}
