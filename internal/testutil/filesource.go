package testutil

import (
	"context"
	"maps"
	"os"
	"slices"
	"strings"
)

type FakeFileSource struct {
	SchemasByFiles map[string][]string
}

func (fake *FakeFileSource) IndexableFiles(_ context.Context, _ []string, _ []string) []string {
	return slices.Collect(maps.Keys(fake.SchemasByFiles))
}

func (fake *FakeFileSource) ReadFile(path string) ([]byte, error) {
	schemas, ok := fake.SchemasByFiles[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	var yaml strings.Builder
	for _, t := range schemas {
		yaml.WriteString(t)
		yaml.WriteString(":\n")
		yaml.WriteString("    type: object\n")
	}
	return []byte(yaml.String()), nil
}
