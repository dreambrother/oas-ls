package file

import (
	"testing"

	"github.com/owenrumney/go-lsp/lsp"
)

func TestToPath(t *testing.T) {
	tests := []struct {
		name string
		uri  lsp.DocumentURI
		goos string
		want string
	}{
		{
			name: "plain",
			uri:  "file:///home/user/api.yml",
			goos: "linux",
			want: "/home/user/api.yml",
		},
		{
			name: "space",
			uri:  "file:///home/user/my%20api.yml",
			goos: "linux",
			want: "/home/user/my api.yml",
		},
		{
			name: "cyrillic",
			uri:  "file:///home/user/%D0%B0%D0%BF%D0%B8.yml",
			goos: "linux",
			want: "/home/user/апи.yml",
		},
		{
			name: "plus is literal",
			uri:  "file:///home/user/a+b.yml",
			goos: "linux",
			want: "/home/user/a+b.yml",
		},
		{
			name: "localhost host",
			uri:  "file://localhost/home/user/api.yml",
			goos: "linux",
			want: "/home/user/api.yml",
		},
		{
			name: "uppercase scheme",
			uri:  "FILE:///home/user/api.yml",
			goos: "linux",
			want: "/home/user/api.yml",
		},
		{
			name: "windows drive",
			uri:  "file:///C:/dir/my%20api.yml",
			goos: "windows",
			want: `C:\dir\my api.yml`,
		},
		{
			name: "windows drive is a regular unix path",
			uri:  "file:///C:/dir/api.yml",
			goos: "linux",
			want: "/C:/dir/api.yml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErr := toPath(string(tt.uri), tt.goos)
			if gotErr != nil {
				t.Fatalf("toPath(%q) failed: %v", tt.uri, gotErr)
			}
			if got != tt.want {
				t.Errorf("toPath(%q) = %q, want %q", tt.uri, got, tt.want)
			}
		})
	}
}

func TestToPath_Error(t *testing.T) {
	tests := []struct {
		name string
		uri  lsp.DocumentURI
	}{
		{name: "untitled", uri: "untitled:Untitled-1"},
		{name: "http", uri: "https://example.com/api.yml"},
		{name: "remote host", uri: "file://server/share/api.yml"},
		{name: "no path", uri: "file://"},
		{name: "relative path", uri: "file:relative/api.yml"},
		{name: "bad escape", uri: "file:///home/user/%zz.yml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, gotErr := toPath(string(tt.uri), "linux"); gotErr == nil {
				t.Errorf("toPath(%q) = %q, want error", tt.uri, got)
			}
		})
	}
}

func TestToURI(t *testing.T) {
	tests := []struct {
		name string
		path string
		goos string
		want string
	}{
		{
			name: "plain",
			path: "/home/user/api.yml",
			goos: "linux",
			want: "file:///home/user/api.yml",
		},
		{
			name: "space",
			path: "/home/user/my api.yml",
			goos: "linux",
			want: "file:///home/user/my%20api.yml",
		},
		{
			name: "cyrillic",
			path: "/home/user/апи.yml",
			goos: "linux",
			want: "file:///home/user/%D0%B0%D0%BF%D0%B8.yml",
		},
		{
			name: "hash",
			path: "/home/user/api#1.yml",
			goos: "linux",
			want: "file:///home/user/api%231.yml",
		},
		{
			name: "windows drive",
			path: `C:\dir\my api.yml`,
			goos: "windows",
			want: "file:///C:/dir/my%20api.yml",
		},
		{
			name: "windows slashed drive",
			path: "C:/dir/api.yml",
			goos: "windows",
			want: "file:///C:/dir/api.yml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toURI(tt.path, tt.goos); got != tt.want {
				t.Errorf("toURI(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestURI_RoundTrip(t *testing.T) {
	tests := []struct {
		name string
		path string
		goos string
	}{
		{name: "unix", path: "/home/user/my api.yml", goos: "linux"},
		{name: "unix cyrillic", path: "/home/user/апи.yml", goos: "linux"},
		{name: "unix hash", path: "/home/user/api#1.yml", goos: "linux"},
		{name: "windows", path: `C:\dir\my api.yml`, goos: "windows"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uri := toURI(tt.path, tt.goos)
			got, gotErr := toPath(uri, tt.goos)
			if gotErr != nil {
				t.Fatalf("toPath(%q) failed: %v", uri, gotErr)
			}
			if got != tt.path {
				t.Errorf("round trip of %q via %q = %q", tt.path, uri, got)
			}
		})
	}
}
