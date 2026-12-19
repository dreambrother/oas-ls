package feature

import (
	"cmp"
	"context"
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/workspace"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
)

// refValuePrefix matches the line prefix up to the opening quote of a quoted
// $ref value, including optional indentation, sequence dash and a simple flow
// mapping start.
var refValuePrefix = regexp.MustCompile(`^\s*(?:-\s+)?(?:\{\s*|,\s*)?\$ref\s*:\s*(["'])`)

func Completion(
	ctx context.Context,
	log *slog.Logger,
	doc *document.Document,
	params *lsp.CompletionParams,
	schemas []workspace.Schema,
) *lsp.CompletionList {
	line, ok := doc.Line(params.Position.Line)
	if !ok {
		log.DebugContext(ctx, "line not found", "line", params.Position.Line)
		return emptyCompletion()
	}
	if !inRefValue(line, params.Position.Character) {
		log.DebugContext(ctx,
			"completion is not applicable",
			"line", params.Position.Line,
			"character", params.Position.Character,
		)
		return emptyCompletion()
	}

	kind := new(lsp.CompletionItemKindClass)
	basePath, err := file.ToPath(doc.URI())
	if err != nil {
		log.WarnContext(ctx, "can't resolve document path", "error", err)
		return emptyCompletion()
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

func emptyCompletion() *lsp.CompletionList {
	return &lsp.CompletionList{Items: []lsp.CompletionItem{}}
}

// inRefValue reports whether character (an LSP UTF-16 column) is inside the
// quoted value of a $ref key on line. It scans only the text before the cursor
// so an auto-inserted closing quote after it does not hide the value.
func inRefValue(line string, character int) bool {
	prefix := utf16Prefix(line, character)
	loc := refValuePrefix.FindStringSubmatchIndex(prefix)
	if loc == nil {
		return false
	}
	quoteIndex := loc[2] // start of the captured opening quote
	quote := prefix[quoteIndex]
	return !hasClosingQuote(prefix[quoteIndex+1:], quote)
}

// utf16Prefix returns the part of s before the given UTF-16 column. A column
// inside a surrogate pair rounds forward, matching LSP client behavior.
func utf16Prefix(s string, character int) string {
	if character <= 0 {
		return ""
	}
	units := 0
	for i, r := range s {
		if units >= character {
			return s[:i]
		}
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
	}
	return s
}

// hasClosingQuote reports whether s contains the closing quote of a scalar
// opened with quote, taking YAML escaping into account.
func hasClosingQuote(s string, quote byte) bool {
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote == '"' {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
		}
		if c != quote {
			continue
		}
		if quote == '\'' && i+1 < len(s) && s[i+1] == '\'' {
			i++ // doubled single quote is an escaped quote
			continue
		}
		return true
	}
	return false
}
