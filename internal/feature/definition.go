package feature

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/textpos"
	"github.com/dreambrother/oas-ls/internal/workspace"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
	"gopkg.in/yaml.v3"
)

// SchemaFinder resolves $ref targets against the schema index. Find receives
// the target path resolved against the current document; implementations must
// canonicalize it before looking up the indexed file.
type SchemaFinder interface {
	Find(path, pointer string) (workspace.Schema, bool)
}

func Definition(
	ctx context.Context,
	log *slog.Logger,
	doc *document.Document,
	params *lsp.DefinitionParams,
	schemas SchemaFinder,
) ([]lsp.LocationLink, error) {
	line, ok := doc.Line(params.Position.Line)
	if !ok {
		log.WarnContext(ctx, "line not found", "line", params.Position.Line)
		return nil, nil
	}
	ref, start, end, ok := parseRef(line)
	if !ok {
		log.DebugContext(ctx, "line is not parseable", "line", line)
		return nil, nil
	}
	path, err := file.ToPath(doc.URI())
	if err != nil {
		log.WarnContext(ctx, "can't resolve document path", "error", err)
		return nil, nil
	}
	loc, ok := findLocation(ref, path, schemas)
	if !ok {
		log.DebugContext(ctx, "definition is not found", "definition", ref, "source", path)
		return nil, nil
	}

	locLink := lsp.LocationLink{
		OriginSelectionRange: &lsp.Range{
			Start: lsp.Position{
				Line:      params.Position.Line,
				Character: textpos.UTF16Column(line, start),
			},
			End: lsp.Position{
				Line:      params.Position.Line,
				Character: textpos.UTF16Column(line, end),
			},
		},
		TargetURI:            loc.URI,
		TargetRange:          loc.Range,
		TargetSelectionRange: loc.Range,
	}
	return []lsp.LocationLink{locLink}, nil
}

// parseRef returns the $ref value of a line together with the 0-based
// code-point offsets of that value within the line.
func parseRef(line string) (ref string, start, end int, ok bool) {
	refNode := &yaml.Node{}
	err := yaml.Unmarshal([]byte(line), refNode)
	if err != nil {
		return "", 0, 0, false
	}
	if refNode.Kind != yaml.DocumentNode || len(refNode.Content) == 0 {
		return "", 0, 0, false
	}
	node := refNode.Content[0]
	for node.Kind == yaml.SequenceNode && len(node.Content) > 0 {
		node = node.Content[0]
	}
	if node.Kind != yaml.MappingNode || len(node.Content) < 2 || node.Content[0].Value != "$ref" {
		return "", 0, 0, false
	}
	value := node.Content[1]
	start = value.Column - 1 // yaml.v3 reports 1-based code-point columns
	if value.Style == yaml.SingleQuotedStyle || value.Style == yaml.DoubleQuotedStyle {
		start++ // a quoted scalar starts at the opening quote
	}
	end = start + utf8.RuneCountInString(value.Value)
	return value.Value, start, end, true
}

func findLocation(ref string, docPath string, schemas SchemaFinder) (lsp.Location, bool) {
	refPath, pointer, found := strings.Cut(ref, "#/")
	if !found {
		path := filepath.Join(filepath.Dir(docPath), filepath.Clean(refPath))
		if fileExists(path) { // if file click
			return lsp.Location{
				URI:   file.ToDocumentURI(path),
				Range: lsp.Range{},
			}, true
		}
		return lsp.Location{}, false
	}

	var targetPath string
	if len(refPath) == 0 { // if current file
		targetPath = docPath
	} else {
		targetPath = filepath.Join(filepath.Dir(docPath), filepath.Clean(refPath))
	}
	schema, ok := schemas.Find(targetPath, pointer)
	if !ok {
		return lsp.Location{}, false
	}

	start := lsp.Position{Line: schema.Line, Character: schema.Character}
	end := lsp.Position{Line: schema.Line, Character: schema.EndCharacter}
	return lsp.Location{
		URI: file.ToDocumentURI(targetPath),
		Range: lsp.Range{
			Start: start,
			End:   end,
		},
	}, true
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
