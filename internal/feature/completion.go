package feature

import (
	"cmp"
	"context"
	"log/slog"
	"path/filepath"
	"slices"

	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/workspace"
	"github.com/owenrumney/go-lsp/lsp"
)

func Completion(
	ctx context.Context,
	log *slog.Logger,
	doc lsp.DocumentURI,
	schemas []workspace.Schema,
) *lsp.CompletionList {
	kind := new(lsp.CompletionItemKindClass)
	basePath, err := file.ToPath(doc)
	if err != nil {
		log.WarnContext(ctx, "can't resolve document path", "error", err)
		return &lsp.CompletionList{}
	}
	basePath = file.CanonicalPath(basePath)
	items := make([]lsp.CompletionItem, 0, len(schemas))

	for _, schema := range schemas {
		text, sameFile, err := refText(basePath, schema.File, schema.Pointer)
		if err != nil {
			log.WarnContext(ctx, "skip schema: can't build ref text", "file", schema.File, "pointer", schema.Pointer, "error", err)
			continue
		}
		items = append(items, lsp.CompletionItem{
			Label: schema.Name,
			LabelDetails: &lsp.CompletionItemLabelDetails{
				Description: text,
			},
			Kind:       kind,
			InsertText: text,
			FilterText: text,
			SortText:   sortKey(sameFile, schema.Name, text),
		})
	}

	// schemas is a map, so without an explicit sort the response order (and the
	// preselected item) would change between requests.
	slices.SortFunc(items, func(a, b lsp.CompletionItem) int {
		return cmp.Compare(a.SortText, b.SortText)
	})

	return &lsp.CompletionList{
		Items: items,
	}
}

// refText builds the $ref value to insert for a schema reference: a bare
// "#/<pointer>" when the schema lives in the document itself, otherwise a
// relative slash-separated file path plus the pointer.
func refText(basePath, file, pointer string) (text string, sameFile bool, err error) {
	targetPath := file
	fragment := "#/" + pointer

	if filepath.Clean(targetPath) == filepath.Clean(basePath) {
		return fragment, true, nil
	}
	rel, err := filepath.Rel(filepath.Dir(basePath), targetPath)
	if err != nil {
		return "", false, err
	}
	return filepath.ToSlash(rel) + fragment, false, nil
}

// sortKey ranks schemas from the current document first and then orders by
// schema name, so the completion list is stable and reads naturally.
func sortKey(sameFile bool, name, text string) string {
	rank := "1"
	if sameFile {
		rank = "0"
	}
	return rank + name + "\t" + text
}
