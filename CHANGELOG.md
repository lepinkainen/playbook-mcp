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

### Changed

- Renamed the project from `llm-shared-mcp` to `playbook`: module path is now
  `github.com/lepinkainen/playbook-mcp`, the MCP server identifies itself as
  `playbook`, resource URIs use the `playbook://` scheme, and the
  `LLM_SHARED_ROOT`/`LLM_SHARED_TOKEN` environment variables are now
  `PLAYBOOK_ROOT`/`PLAYBOOK_TOKEN`. The content repository it reads is still
  called `llm-shared` and is unaffected.
