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
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
	"gopkg.in/yaml.v3"
)

func Definition(
	ctx context.Context,
	log *slog.Logger,
	doc *document.Document,
	params *lsp.DefinitionParams,
	docs *document.Store,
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
	loc, ok := findLocation(ref, path, docs)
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
	if refNode.Kind == yaml.DocumentNode {
		refNode = refNode.Content[0]
		if refNode.Kind == yaml.MappingNode && refNode.Content[0].Value == "$ref" {
			value := refNode.Content[1]
			start = value.Column - 1 // yaml.v3 reports 1-based code-point columns
			if value.Style == yaml.SingleQuotedStyle || value.Style == yaml.DoubleQuotedStyle {
				start++ // a quoted scalar starts at the opening quote
			}
			end = start + utf8.RuneCountInString(value.Value)
			return value.Value, start, end, true
		}
	}
	return "", 0, 0, false
}

func findLocation(ref string, docPath string, docs *document.Store) (lsp.Location, bool) {
	path, pointer, found := strings.Cut(ref, "#/")
	if !found {
		refPath := filepath.Join(filepath.Dir(docPath), filepath.Clean(path))
		if fileExists(refPath) { // if file click
			return lsp.Location{
				URI:   file.ToDocumentURI(refPath),
				Range: lsp.Range{},
			}, true
		}
		return lsp.Location{}, false
	}

	var targetPath string
	if len(path) == 0 { // if current file
		targetPath = docPath
	} else {
		targetPath = filepath.Join(filepath.Dir(docPath), filepath.Clean(path))
	}
	data, ok := readFile(targetPath, docs)

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return lsp.Location{}, false
	}

	n, ok := resolvePointer(&doc, pointer)
	if !ok {
		return lsp.Location{}, false
	}

	start, end := nodeRange(data, n)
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

func readFile(path string, docs *document.Store) ([]byte, bool) {
	if doc, ok := docs.Get(file.ToDocumentURI(path)); ok {
		return []byte(doc.Text()), true
	} else {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, false
		}
		return data, true
	}
}

func resolvePointer(n *yaml.Node, pointer string) (*yaml.Node, bool) {
	if n.Kind != yaml.DocumentNode {
		return nil, false
	}
	if len(n.Content) == 0 {
		return nil, false
	}
	n = n.Content[0]

	var title *yaml.Node
	ok := true
	for segment := range strings.SplitSeq(pointer, "/") {
		title, n, ok = resolveSegment(n, segment)
		if !ok {
			return nil, false
		}
	}
	return title, true
}

func resolveSegment(n *yaml.Node, s string) (title *yaml.Node, content *yaml.Node, ok bool) {
	if n.Kind != yaml.MappingNode {
		return nil, nil, false
	}
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == s {
			return n.Content[i], n.Content[i+1], true
		}
	}
	return nil, nil, false
}

// nodeRange converts a yaml.v3 node into an LSP Range. yaml.v3 reports 1-based
// lines and code-point columns, while LSP (given the advertised UTF-16
// encoding) uses 0-based lines and UTF-16 code-unit offsets.
func nodeRange(data []byte, n *yaml.Node) (start, end lsp.Position) {
	line := n.Line - 1
	var text string
	if lines := strings.Split(string(data), "\n"); line >= 0 && line < len(lines) {
		text = lines[line]
	}
	start = lsp.Position{Line: line, Character: textpos.UTF16Column(text, n.Column-1)}
	end = lsp.Position{Line: line, Character: start.Character + textpos.UTF16Len(n.Value)}
	return start, end
}
