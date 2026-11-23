package handler

// InitOptions holds options read from the LSP initialize request.
type InitOptions struct {
	// ExcludeDirs lists directories, relative to each workspace root, that are
	// skipped during workspace indexing. VCS metadata (.git, .hg, .svn) is
	// always skipped and does not need to be listed.
	ExcludeDirs []string `json:"excludeDirs"`
}
