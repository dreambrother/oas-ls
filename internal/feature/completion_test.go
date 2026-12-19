package feature

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dreambrother/oas-ls/internal/file"
	"github.com/dreambrother/oas-ls/internal/testutil"
	"github.com/dreambrother/oas-ls/internal/textpos"
	"github.com/dreambrother/oas-ls/internal/workspace"
	"github.com/owenrumney/go-lsp/document"
	"github.com/owenrumney/go-lsp/lsp"
)

func TestCompletion(t *testing.T) {
	schemas := []workspace.Schema{
		{
			Name:    "TypeOne",
			File:    "/components/common.yml",
			Pointer: "TypeOne",
		},
		{
			Name:    "TypeTwo",
			File:    "/components/common.yml",
			Pointer: "TypeTwo",
		},
		{
			Name:    "RequestOne",
			File:    "/api.yml",
			Pointer: "components/schemas/RequestOne",
		},
		{
			Name:    "ResponseOne",
			File:    "/api.yml",
			Pointer: "components/schemas/ResponseOne",
		},
	}

	doc := testDocument(t, "file:///test.yml", `$ref: "`)
	completions := Completion(
		t.Context(),
		testutil.NewLogger(t),
		doc,
		completionParams(doc, 0, 7),
		schemas,
	)

	for _, schema := range schemas {
		want := strings.TrimPrefix(schema.File, "/") + "#/" + schema.Pointer
		expectCompletion(t, want, schema, completions)
	}
}

func TestCompletion_SymlinkedBasePath(t *testing.T) {
	realRoot := file.CanonicalDir(t.TempDir())
	alias := filepath.Join(file.CanonicalDir(t.TempDir()), "alias")
	if err := os.Symlink(realRoot, alias); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	schema := workspace.Schema{
		Name:    "DataContainer",
		File:    filepath.Join(realRoot, "components.yaml"),
		Pointer: "DataContainer",
	}
	doc := testDocument(t, file.ToDocumentURI(filepath.Join(alias, "api.yaml")), `$ref: "`)
	completions := Completion(
		t.Context(),
		testutil.NewLogger(t),
		doc,
		completionParams(doc, 0, 7),
		[]workspace.Schema{schema},
	)

	expectCompletion(t, "components.yaml#/DataContainer", schema, completions)
}

func TestCompletion_CurrentPathIsConsidered(t *testing.T) {
	schema := workspace.Schema{
		Name:    "DataContainer",
		File:    "/components/data.yml",
		Pointer: "DataContainer",
	}
	schemas := []workspace.Schema{schema}

	doc := testDocument(t, "file:///components/data.yml", `$ref: "`)
	completions := Completion(
		t.Context(),
		testutil.NewLogger(t),
		doc,
		completionParams(doc, 0, 7),
		schemas,
	)

	if len(completions.Items) != 1 {
		t.Fatal("expected single completion")
	}
	expectCompletion(t, "#/DataContainer", schema, completions)
}

func TestCompletion_SortedAndRanked(t *testing.T) {
	schemas := []workspace.Schema{
		{
			Name:    "LocalType",
			File:    "/components/local.yml",
			Pointer: "LocalType",
		},
		{
			Name:    "Zeta",
			File:    "/components/other.yml",
			Pointer: "Zeta",
		},
		{
			Name:    "Alpha",
			File:    "/components/other.yml",
			Pointer: "Alpha",
		},
	}
	doc := testDocument(t, "file:///components/local.yml", `$ref: "`)
	newList := func() *lsp.CompletionList {
		return Completion(t.Context(), testutil.NewLogger(t), doc, completionParams(doc, 0, 7), schemas)
	}

	first, second := newList(), newList()

	if got, want := sortTexts(first), sortTexts(second); !slices.Equal(got, want) {
		t.Errorf("completion order is not stable: %v vs %v", got, want)
	}
	if !slices.IsSortedFunc(first.Items, func(a, b lsp.CompletionItem) int {
		return cmp.Compare(a.SortText, b.SortText)
	}) {
		t.Errorf("items are not sorted by SortText: %v", sortTexts(first))
	}
	if got, want := labels(first), []string{"LocalType", "Alpha", "Zeta"}; !slices.Equal(got, want) {
		t.Errorf("labels = %v, want %v (current-file type first, then by name)", got, want)
	}
	if !strings.HasPrefix(first.Items[0].SortText, "0") {
		t.Errorf("current-file item must be ranked first, sortText = %q", first.Items[0].SortText)
	}
	for _, c := range first.Items[1:] {
		if !strings.HasPrefix(c.SortText, "1") {
			t.Errorf("cross-file item must have rank 1, sortText = %q", c.SortText)
		}
	}
}

func expectCompletion(
	t *testing.T,
	wantInsertText string,
	schema workspace.Schema,
	completions *lsp.CompletionList,
) {
	t.Helper()
	if len(completions.Items) == 0 {
		t.Fatal("expected not empty completion list")
	}
	for _, c := range completions.Items {
		if wantInsertText != c.InsertText {
			continue
		}
		if schema.Name != c.Label {
			t.Errorf("expect Label %q but was %q", schema.Name, c.Label)
		}
		if c.LabelDetails == nil {
			t.Fatal("expect LabelDetails to be set")
		}
		if wantInsertText != c.LabelDetails.Description {
			t.Errorf("expect Description %q but was %q", wantInsertText, c.LabelDetails.Description)
		}
		if wantInsertText != c.FilterText {
			t.Errorf("expect FilterText %q but was %q", wantInsertText, c.FilterText)
		}
		// Insertion relies on the client's word range for now, see README.
		if c.TextEdit != nil {
			t.Errorf("expect no TextEdit, but was %+v", c.TextEdit)
		}
		return
	}
	t.Errorf("completion %q not found in %v", wantInsertText, completions)
}

func testDocument(t *testing.T, uri lsp.DocumentURI, text string) *document.Document {
	t.Helper()
	doc, err := document.NewStore().Open(&lsp.DidOpenTextDocumentParams{
		TextDocument: lsp.TextDocumentItem{URI: uri, LanguageID: "yaml", Version: 1, Text: text},
	})
	if err != nil {
		t.Fatalf("open document: %v", err)
	}
	return doc
}

func completionParams(doc *document.Document, line, character int) *lsp.CompletionParams {
	return &lsp.CompletionParams{
		TextDocumentPositionParams: lsp.TextDocumentPositionParams{
			TextDocument: lsp.TextDocumentIdentifier{URI: doc.URI()},
			Position:     lsp.Position{Line: line, Character: character},
		},
	}
}

// splitCursor splits a test line on the | cursor marker and returns the line
// without the marker plus the UTF-16 column of the cursor.
func splitCursor(t *testing.T, marked string) (line string, character int) {
	t.Helper()
	before, after, ok := strings.Cut(marked, "|")
	if !ok {
		t.Fatalf("no cursor marker in %q", marked)
	}
	if strings.Contains(after, "|") {
		t.Fatalf("multiple cursor markers in %q", marked)
	}
	return before + after, textpos.UTF16Len(before)
}

func TestInRefValue(t *testing.T) {
	tests := []struct {
		name   string
		marked string
		want   bool
	}{
		{"after opening double quote", `$ref: "|`, true},
		{"after opening single quote", `$ref: '|`, true},
		{"between auto-closed quotes", `$ref: "|"`, true},
		{"inside value before closing quote", `$ref: "#/Foo|"`, true},
		{"unclosed value", `$ref: "#/components/schemas/Sea|`, true},
		{"indented", `  $ref:   "|`, true},
		{"sequence item", `- $ref: "|`, true},
		{"flow mapping", `{ $ref: "|`, true},
		{"flow mapping after comma", `, $ref: "|`, true},
		{"unicode prefix", `$ref: "😀|`, true},
		{"unicode before closing quote", `$ref: "😀|"`, true},
		{"unicode after closing quote", `$ref: "😀"|`, false},
		{"escaped double quote", `$ref: "a\"|`, true},
		{"escaped backslashes before closing quote", `$ref: "a\\"|`, false},
		{"escaped backslashes before escaped quote", `$ref: "a\\\"|`, true},
		{"escaped single quote", `$ref: 'it''s|`, true},
		{"before key", `|$ref: "`, false},
		{"before opening quote", `$ref: |"`, false},
		{"after closing quote", `$ref: "#/Foo"|`, false},
		{"after closing quote and comment", `$ref: "#/Foo"| # comment`, false},
		{"after value in description", `description: "$ref: "|`, false},
		{"inside description with ref text", `description: "$ref: |"`, false},
		{"comment line", `# $ref: "|`, false},
		{"key without dollar", `ref: "|`, false},
		{"quoted key", `"$ref": "|`, false},
		{"plain scalar", `$ref: |`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line, character := splitCursor(t, tt.marked)
			if got := inRefValue(line, character); got != tt.want {
				t.Errorf("inRefValue(%q, %d) = %v, want %v", line, character, got, tt.want)
			}
		})
	}
}

func TestCompletion_OutsideRefValue(t *testing.T) {
	schemas := []workspace.Schema{{Name: "TypeOne", File: "/api.yml", Pointer: "TypeOne"}}
	tests := []struct {
		name   string
		marked string
	}{
		{"plain yaml", `type: |object`},
		{"description with ref text", `description: "$ref: |"`},
		{"after closing quote", `$ref: "#/TypeOne"|`},
		{"without dollar", `ref: "|`},
		{"comment", `# $ref: "|`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line, character := splitCursor(t, tt.marked)
			doc := testDocument(t, "file:///api.yml", line)
			completions := Completion(
				t.Context(),
				testutil.NewLogger(t),
				doc,
				completionParams(doc, 0, character),
				schemas,
			)
			if completions.Items == nil {
				t.Fatal("expected non-nil items so JSON encodes an empty array")
			}
			if len(completions.Items) != 0 {
				t.Errorf("expected no completions, got %v", labels(completions))
			}
		})
	}
}

func TestCompletion_LineOutOfRange(t *testing.T) {
	schemas := []workspace.Schema{{Name: "TypeOne", File: "/api.yml", Pointer: "TypeOne"}}
	doc := testDocument(t, "file:///api.yml", `$ref: "`)

	completions := Completion(
		t.Context(),
		testutil.NewLogger(t),
		doc,
		completionParams(doc, 1, 7),
		schemas,
	)

	if completions.Items == nil {
		t.Fatal("expected non-nil items")
	}
	if len(completions.Items) != 0 {
		t.Errorf("expected no completions, got %v", labels(completions))
	}
}

func sortTexts(list *lsp.CompletionList) []string {
	res := make([]string, len(list.Items))
	for i, c := range list.Items {
		res[i] = c.SortText
	}
	return res
}

func labels(list *lsp.CompletionList) []string {
	res := make([]string, len(list.Items))
	for i, c := range list.Items {
		res[i] = c.Label
	}
	return res
}

func Test_refText(t *testing.T) {
	tests := []struct {
		name         string
		basePath     string
		file         string
		pointer      string
		want         string
		wantSameFile bool
	}{
		{
			name:     "one level",
			basePath: "/home/sources/proj/src/api/public.yml",
			file:     "/home/sources/proj/src/common/components.yml",
			pointer:  "TypeOne",
			want:     "../common/components.yml#/TypeOne",
		},
		{
			name:     "two levels",
			basePath: "/home/sources/proj/src/api/components/public.yml",
			file:     "/home/sources/proj/src/common/components.yml",
			pointer:  "TypeTwo",
			want:     "../../common/components.yml#/TypeTwo",
		},
		{
			name:     "components/schemas",
			basePath: "/home/sources/proj/src/api/public.yml",
			file:     "/home/sources/proj/src/components/api/private.yml",
			pointer:  "components/schemas/TypeThree",
			want:     `../components/api/private.yml#/components/schemas/TypeThree`,
		},
		{
			name:         "current file",
			basePath:     "/home/sources/proj/src/api/public.yml",
			file:         "/home/sources/proj/src/api/public.yml",
			pointer:      "components/schemas/RequestOne",
			want:         "#/components/schemas/RequestOne",
			wantSameFile: true,
		},
		{
			name:         "current file with unclean path",
			basePath:     "/home/sources/proj/src/api/public.yml",
			file:         "/home/sources/proj/src/api/./public.yml",
			pointer:      "TypeOne",
			want:         "#/TypeOne",
			wantSameFile: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotSameFile, gotErr := refText(tt.basePath, tt.file, tt.pointer)
			if gotErr != nil {
				t.Fatalf("refText() failed: %v", gotErr)
			}
			if tt.want != got {
				t.Errorf("refText() = %v, want %v", got, tt.want)
			}
			if tt.wantSameFile != gotSameFile {
				t.Errorf("refText() sameFile = %v, want %v", gotSameFile, tt.wantSameFile)
			}
		})
	}
}
