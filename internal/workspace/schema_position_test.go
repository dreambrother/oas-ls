package workspace

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func mappingKey(t *testing.T, src string, index int) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatalf("unmarshal %q: %v", src, err)
	}
	root := doc.Content[0]
	return root.Content[index*2]
}

func TestKeyPosition(t *testing.T) {
	tests := []struct {
		name          string
		src           string
		keyIndex      int
		wantLine      int
		wantCharacter int
		wantEndChar   int
	}{
		{
			name:          "plain at line start",
			src:           "Foo: 1\n",
			keyIndex:      0,
			wantLine:      0,
			wantCharacter: 0,
			wantEndChar:   3,
		},
		{
			name:          "indented plain",
			src:           "  Foo: 1\n",
			keyIndex:      0,
			wantLine:      0,
			wantCharacter: 2,
			wantEndChar:   5,
		},
		{
			name:          "second line",
			src:           "first: 1\nFoo: 2\n",
			keyIndex:      1,
			wantLine:      1,
			wantCharacter: 0,
			wantEndChar:   3,
		},
		{
			name:          "single quoted",
			src:           "    'Foo': 1\n",
			keyIndex:      0,
			wantLine:      0,
			wantCharacter: 5,
			wantEndChar:   8,
		},
		{
			name:          "single quoted with doubled quote",
			src:           "    'it''s': 1\n",
			keyIndex:      0,
			wantLine:      0,
			wantCharacter: 5,
			wantEndChar:   10,
		},
		{
			name:          "empty single quoted",
			src:           "    '': 1\n",
			keyIndex:      0,
			wantLine:      0,
			wantCharacter: 5,
			wantEndChar:   5,
		},
		{
			name:          "double quoted with escaped quote",
			src:           "    \"a\\\"b\": 1\n",
			keyIndex:      0,
			wantLine:      0,
			wantCharacter: 5,
			wantEndChar:   9,
		},
		{
			name:          "double quoted with escaped backslash",
			src:           "    \"a\\\\b\": 1\n",
			keyIndex:      0,
			wantLine:      0,
			wantCharacter: 5,
			wantEndChar:   9,
		},
		{
			name:          "non-BMP key",
			src:           "    😀: 1\n",
			keyIndex:      0,
			wantLine:      0,
			wantCharacter: 4,
			wantEndChar:   6,
		},
		{
			name:          "cyrillic key",
			src:           "    Ёж: 1\n",
			keyIndex:      0,
			wantLine:      0,
			wantCharacter: 4,
			wantEndChar:   6,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := mappingKey(t, tt.src, tt.keyIndex)
			line, character, endCharacter := keyPosition(key, strings.Split(tt.src, "\n"))
			if line != tt.wantLine {
				t.Errorf("line = %d, want %d", line, tt.wantLine)
			}
			if character != tt.wantCharacter {
				t.Errorf("character = %d, want %d", character, tt.wantCharacter)
			}
			if endCharacter != tt.wantEndChar {
				t.Errorf("endCharacter = %d, want %d", endCharacter, tt.wantEndChar)
			}
		})
	}
}

func TestKeyPosition_LineOutOfRange(t *testing.T) {
	key := &yaml.Node{Line: 10, Column: 1, Value: "Foo"}
	line, character, endCharacter := keyPosition(key, []string{""})
	if line != 9 || character != 0 || endCharacter != 0 {
		t.Fatalf("keyPosition = (%d, %d, %d), want (9, 0, 0)", line, character, endCharacter)
	}
}

func TestKeyCodePointRange_UnclosedQuoteFallsBackToValue(t *testing.T) {
	key := &yaml.Node{Style: yaml.SingleQuotedStyle, Column: 5, Value: "Foo"}
	start, end := keyCodePointRange(key, "    'Foo")
	if start != 4 || end != 7 {
		t.Fatalf("keyCodePointRange = (%d, %d), want (4, 7)", start, end)
	}
}

func TestQuotedEnd(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		start   int
		quote   rune
		doubled bool
		want    int
		wantOK  bool
	}{
		{name: "single quoted", line: "'Bar':", start: 0, quote: '\'', doubled: true, want: 4, wantOK: true},
		{name: "single quoted with doubled quote", line: "'it''s':", start: 0, quote: '\'', doubled: true, want: 6, wantOK: true},
		{name: "double quoted with escaped quote", line: `"a\"b":`, start: 0, quote: '"', doubled: false, want: 5, wantOK: true},
		{name: "double quoted with escaped backslash", line: `"a\\b":`, start: 0, quote: '"', doubled: false, want: 5, wantOK: true},
		{name: "not a quote at start", line: "x'Bar':", start: 0, quote: '\'', doubled: true, want: 0, wantOK: false},
		{name: "start out of range", line: "'Bar':", start: 10, quote: '\'', doubled: true, want: 0, wantOK: false},
		{name: "unclosed single quote", line: "'Bar", start: 0, quote: '\'', doubled: true, want: 0, wantOK: false},
		{name: "unclosed double quote", line: `"Bar`, start: 0, quote: '"', doubled: false, want: 0, wantOK: false},
		{name: "trailing backslash in double quoted", line: `"abc\`, start: 0, quote: '"', doubled: false, want: 0, wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := quotedEnd(tt.line, tt.start, tt.quote, tt.doubled)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if got != tt.want {
				t.Errorf("quotedEnd = %d, want %d", got, tt.want)
			}
		})
	}
}
