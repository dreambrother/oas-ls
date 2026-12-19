package workspace

import (
	"unicode/utf8"

	"github.com/dreambrother/oas-ls/internal/textpos"
	"gopkg.in/yaml.v3"
)

// keyPosition converts a yaml.v3 key node into a 0-based LSP range.
// yaml.v3 reports 1-based lines and code-point columns, while LSP (given the
// advertised UTF-16 encoding) uses 0-based lines and UTF-16 code units.
func keyPosition(key *yaml.Node, lines []string) (line, character, endCharacter int) {
	line = key.Line - 1
	if line < 0 || line >= len(lines) {
		return line, 0, 0
	}
	text := lines[line]
	start, end := keyCodePointRange(key, text)
	return line, textpos.UTF16Column(text, start), textpos.UTF16Column(text, end)
}

// keyCodePointRange returns the 0-based code-point range of the key token in
// line. Quoted keys are reported without their quotes but with the source
// escapes, so the range covers the actual characters in the document.
func keyCodePointRange(key *yaml.Node, line string) (start, end int) {
	start = key.Column - 1
	switch key.Style {
	case yaml.SingleQuotedStyle:
		if end, ok := quotedEnd(line, start, '\'', true); ok {
			return start + 1, end
		}
	case yaml.DoubleQuotedStyle:
		if end, ok := quotedEnd(line, start, '"', false); ok {
			return start + 1, end
		}
	}
	return start, start + utf8.RuneCountInString(key.Value)
}

// quotedEnd finds the closing quote that starts at code-point offset start in
// line. When doubled is true, two consecutive quotes denote an escaped quote.
func quotedEnd(line string, start int, quote rune, doubled bool) (int, bool) {
	runes := []rune(line)
	if start < 0 || start >= len(runes) || runes[start] != quote {
		return 0, false
	}
	for i := start + 1; i < len(runes); i++ {
		if doubled {
			if runes[i] == quote {
				if i+1 < len(runes) && runes[i+1] == quote {
					i++
					continue
				}
				return i, true
			}
			continue
		}
		if runes[i] == '\\' {
			i++
			continue
		}
		if runes[i] == quote {
			return i, true
		}
	}
	return 0, false
}
