package file

import (
	"fmt"
	"net/url"
	"runtime"
	"strings"

	"github.com/owenrumney/go-lsp/lsp"
)

func ToDocumentURI(path string) lsp.DocumentURI {
	return lsp.DocumentURI(ToURI(path))
}

// ToURI converts a filesystem path into a file:// URI. The path is expected to
// be absolute; relative paths are not resolved. UNC paths are not supported.
func ToURI(path string) string {
	return toURI(path, runtime.GOOS)
}

func toURI(path string, goos string) string {
	p := toSlash(path, goos)
	// A Windows drive path ("C:/dir/file") must be rooted in a file URI:
	// "file:///C:/dir/file".
	if goos == "windows" && len(p) >= 2 && p[1] == ':' {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// ToPath converts a file:// URI into a filesystem path. It returns an error if
// the URI does not denote a local file (for example, untitled: or https: URIs).
func ToPath(doc lsp.DocumentURI) (string, error) {
	return toPath(string(doc), runtime.GOOS)
}

func toPath(raw string, goos string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse document URI %q: %w", raw, err)
	}
	if u.Scheme != "file" {
		return "", fmt.Errorf("document URI %q is not a file URI", raw)
	}
	if u.Host != "" && u.Host != "localhost" {
		return "", fmt.Errorf("document URI %q has unsupported host %q", raw, u.Host)
	}
	p := u.Path // already percent-decoded by url.Parse
	// "file:///C:/dir/file" is parsed as path "/C:/dir/file".
	if goos == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	if p == "" {
		return "", fmt.Errorf("document URI %q has empty path", raw)
	}
	return fromSlash(p, goos), nil
}

func toSlash(path string, goos string) string {
	if goos == "windows" {
		return strings.ReplaceAll(path, `\`, "/")
	}
	return path
}

func fromSlash(path string, goos string) string {
	if goos == "windows" {
		return strings.ReplaceAll(path, "/", `\`)
	}
	return path
}
