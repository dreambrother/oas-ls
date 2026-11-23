package testutil

import (
	"bytes"
	"log/slog"
	"testing"
)

func NewLogger(t *testing.T) *slog.Logger {
	t.Helper()
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("captured logs:\n%s", buf.String())
		}
	})
	return log
}
