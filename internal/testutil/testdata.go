package testutil

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/owenrumney/go-lsp/lsp"
)

func LoadTestData(t *testing.T, name string) (lsp.DocumentURI, string) {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return lsp.DocumentURI(file.ToURI(path)), string(data)
}

func LoadTestDir(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}
