# oas-ls

A language server (LSP) for OpenAPI specs, written in Go.

**Status: early development.** Version `0.1.0`, unreleased. APIs and behavior may change.

## Supported formats

Only **YAML** specs are supported so far (`.yaml`, `.yml`, `.YAML`, `.YML`).

## Features

- [x] **Go to definition** for `$ref`
- [x] **Completions** for `$ref` targets
- [ ] **Find usages / references**
- [ ] **Rename** a symbol and update all its `$ref`s
- [ ] **Work Done Progress** ($/progress)

## Configuration

Behavior is configured through the LSP `initialize` request
(`initializationOptions`); the log level is set with an environment variable.

### `excludeDirs`

Additional directories to skip while building the workspace index. Each entry is
resolved relative to every workspace root, so both top-level (`vendor`) and
nested (`internal/generated`) directories work. Matching is by exact directory
path — globs and regular expressions are not supported — and the whole subtree
is skipped.

Repository metadata (`.git`, `.hg`, `.svn`) is always skipped by directory name
and does not need to be listed: the option only adds directories.

Entries that cannot be resolved inside a workspace root are ignored with a
warning: absolute paths, `.`, `..` and paths escaping the root. Entries are
trimmed, de-duplicated and sorted.

```json
{
  "excludeDirs": ["node_modules", "vendor"]
}
```

In Zed, pass it as the language server's `initialization_options`:

```json
{
  "lsp": {
    "oas-ls": {
      "initialization_options": {
        "excludeDirs": ["node_modules", "vendor"]
      }
    }
  }
}
```

Only YAML files (`.yaml`, `.yml`, `.YAML`, `.YML`) are indexed anyway, so
exclusions mainly reduce scan time. The exclude list is read from
`initializationOptions` at `initialize`, so restart the server after changing it.

Workspace folders can be added or removed at runtime
(`workspace/didChangeWorkspaceFolders`): the workspace index is rebuilt for the
new set of roots, and file watchers are re-registered for the updated set of
folders when the client supports dynamic watched-file registration. `excludeDirs`
applies to every workspace root, including roots added later. Opening a workspace
without folders indexes open documents in standalone mode; removing the last
folder drops its files from the index and stops indexing them.

### `OAS_LS_LOG_LEVEL`

Logs are written to stderr — stdout carries the LSP protocol — and default to
the `info` level. Set `OAS_LS_LOG_LEVEL` to `debug` to see workspace indexing
details. The standard slog names (`debug`, `info`, `warn`, `error`), in any
case, are accepted; an unknown value falls back to `info`.

In Zed, pass it via the language server's `binary.env` (this works even when
the binary is resolved from `PATH`):

```json
{
  "lsp": {
    "oas-ls": {
      "binary": {
        "env": { "OAS_LS_LOG_LEVEL": "debug" }
      }
    }
  }
}
```

## Known limitations

### Indexing

- **Asynchronous indexing.** Workspace scans and debounced file reindexes run in
the background. While an update is pending, completions and go to definition
may be based on the previously indexed state.

### Go to definition

- **Line-based targeting.** `$ref` is detected by parsing the single line under
the cursor, not the syntax node at the exact cursor position. Schema keys are
expected on a single line without YAML tags or anchors; unusual key forms may
be highlighted approximately.
- **Only indexed schemas are resolved.** A `$ref` pointer resolves only when it
names an indexed schema: a schema-like mapping at the document root or under
`components/schemas`. Refs to other components (such as `components/responses`
or `components/parameters`), nested subschemas and array items are not
resolved.
- **Only indexed targets are resolved.** Pointer targets must be part of the
workspace index; files outside the workspace roots or inside excluded
directories are not found. File-only refs (`$ref: path`) only check that the
file exists on disk.
- **Pointer matching is verbatim.** Indexed schema keys are JSON-Pointer-escaped
(`/` as `~1`, `~` as `~0`), and the `$ref` pointer is compared with them
verbatim; percent-encoded fragments (for example `%7B` for `{`) are not
decoded.

### Completions

- **Only inside a quoted `$ref` value.** Completions are offered only when the
  text before the cursor on the current line is `$ref: "` or `$ref: '` (with
  optional indentation, a sequence dash `- `, and a simple flow mapping
  start `{ ` or `, `). The line is checked lexically without parsing YAML, so
  comments, quoted keys such as `"$ref":`, block scalars, and multi-line quoted
  values are not recognized. A closing quote after the cursor (for example, an
  auto-inserted pair) does not prevent completion.
- **Insertion relies on the editor's word range.** The server does not send
`textEdit`, so the client decides what to replace. Editing in the middle of an
existing `$ref` value may leave a trailing fragment, and unquoted values are not
handled (`#/...` outside quotes is a YAML comment).
- **Only schema-like mappings are indexed.** A mapping counts as a schema when
it has a `type`, `allOf`, `oneOf`, `anyOf` or `$ref` key.

## Editors

### Zed

A Zed extension that runs `oas-ls` for YAML files lives in
[`editors/zed`](editors/zed). See its
[README](editors/zed/README.md) for build, dev-install and settings
instructions.

```sh
go install ./cmd/oas-ls   # make the server available on PATH
cd editors/zed && make check
```
