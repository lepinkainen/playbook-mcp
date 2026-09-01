# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Read-only MCP server over a mounted `llm-shared` checkout
- Tools: `list_guidelines`, `get_guideline`, `search_guidelines`, `list_templates`, `get_template`
- MCP resources at `llm-shared://<path>`, one per indexed file
- Path-convention classification into `generic` and per-language scopes
- stdio and streamable HTTP transports, with a `/whoami` endpoint on HTTP
- mtime-based content refresh, so a `git pull` in the mounted directory takes
  effect without a restart
- `-write` flag and `add_guidance` tool: appends text to an existing guideline
  document (whole file or one named section), written atomically; the server
  performs no git operations, and only ever registers the tool when `-write`
  is set
- Audit framing: `list_guidelines` also returns the templates for the requested
  scope with their destination paths, so a conformance check can see which
  prescribed files a project is missing; `get_guideline` reports the template
  ids its prose references
- `add_guidance` requires explicit user approval: non-read-only tool
  annotations plus MCP elicitation of the exact text, falling back to the
  host's tool-approval prompt when the client offers no elicitation capability
- `-auth-token-file` flag and `$LLM_SHARED_TOKEN` bearer auth on the HTTP
  transport, required to start with `-write`, applied to `/mcp` and `/` but
  not `/whoami`
- Production HTTP defaults: `SessionTimeout` (idle sessions previously never
  closed) and `DisableLocalhostProtection` on the streamable HTTP handler
  (loopback binds behind a reverse proxy previously 403'd every request),
  `http.NewCrossOriginProtection()` wrapping in its place, and `IdleTimeout`
  on the `http.Server` (`WriteTimeout` deliberately left unset — it would
  sever SSE streams)
- `-addr` reads a `PLAYBOOK_ADDR` environment fallback, matching `-root`
- `-check` flag: validates `-root` against the catalog and exits, without
  serving — used by `scripts/publish.sh` to gate a restart on a bad checkout
- Rejected/unauthenticated HTTP requests now log a warning with the remote
  address and path (never the supplied token)
- `configs/systemd/playbook.service` (systemd user unit) and
  `configs/playbook.env.example`, following the `feed-forge` deployment
  pattern: address, root and token all come from the environment file, so the
  unit itself never needs editing
- `scripts/publish.sh` and a `task publish`: atomic upload, `-check`
  validation with the new binary, and a service restart
- `task install` now registers the stdio binary as `playbook-dev` (local
  scope); the remote deployment is registered by hand as `playbook` (user
  scope), documented in the README

### Changed

- `build-linux` now targets arm64 (the VPS architecture) instead of amd64,
  parameterized via a `GOARCH` var, adds `-trimpath` and `-s -w`, and no
  longer depends on `lint` (which runs `gofmt -w` and would mutate source
  mid-build)
- Renamed the project from `llm-shared-mcp` to `playbook`: module path is now
  `github.com/lepinkainen/playbook-mcp`, the MCP server identifies itself as
  `playbook`, resource URIs use the `playbook://` scheme, and the
  `LLM_SHARED_ROOT`/`LLM_SHARED_TOKEN` environment variables are now
  `PLAYBOOK_ROOT`/`PLAYBOOK_TOKEN`. The content repository it reads is still
  called `llm-shared` and is unaffected.
