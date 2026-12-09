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
	"github.com/dreambrother/oas-ls/internal/workspace"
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

	completions := Completion(
		t.Context(),
		testutil.NewLogger(t),
		"file:///test.yml",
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
	completions := Completion(
		t.Context(),
		testutil.NewLogger(t),
		file.ToDocumentURI(filepath.Join(alias, "api.yaml")),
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

	completions := Completion(
		t.Context(),
		testutil.NewLogger(t),
		"file:///components/data.yml",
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
	newList := func() *lsp.CompletionList {
		return Completion(t.Context(), testutil.NewLogger(t), "file:///components/local.yml", schemas)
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
