# llm-shared-mcp — Project Purpose

## What it is

An MCP server that serves the contents of the `llm-shared` repository — shared
development conventions, per-language guidelines and file templates — to any
MCP-capable agent, and, when `-write` is enabled, lets an agent append guidance
back to it.

It exists to replace the previous distribution model. `llm-shared` was vendored
into roughly thirty projects as a git submodule, and keeping thirty submodule
pointers current was the main cost of the arrangement. Pointing an agent at one
server removes that cost entirely: there is a single copy of the content, and it
is current by definition.

The server does not own any content. It reads a checkout of `llm-shared` from a
directory given at startup and reflects whatever is on disk. When `-write` is
set, it also writes to that checkout — the one capability the submodule
arrangement had that a read-only server would have lost: an agent working in
any project can add guidance and have it stick.

## Current capabilities

- Six tools when `-write` is set, five otherwise: `list_guidelines`,
  `get_guideline`, `search_guidelines`, `list_templates`, `get_template`, and
  `add_guidance`
- MCP resources at `llm-shared://<path>`, one per indexed file, for clients that
  support resource browsing (`@`-mentions in Claude Code)
- Content is classified by path convention into scopes — `generic` for
  language-agnostic guidance, and one scope per language (`go`, `python`,
  `javascript`, `swift`, `swiftui`)
- Documents are indexed by heading, so large files can be fetched one section at
  a time instead of whole
- Two transports from one binary: stdio for local use, streamable HTTP for
  remote use

## Direction

A public HTTPS deployment on a VPS, reachable from several machines, behind a
reverse proxy and a bearer token — this is now real, not aspirational. Local
stdio use remains the default for a single machine.

MCP prompts are deliberately absent. They are worth adding only once real usage
shows which bundles of documents repeat.

## Constraints

- **Writes are gated behind `-write`** (default off), confined to appending
  into an already-indexed guideline document — creating a new document is not
  supported — and require a bearer token whenever the transport is HTTP. A
  deployment run without `-write` stays read-only by construction: the write
  tool is never registered, not merely refused at call time.
- **Writes require explicit user approval.** The corpus is a living guide of
  best practices, not absolute truth: an agent is expected to flag where a
  project's approach is better rather than silently conforming it, and to
  propose guide changes rather than make them. `add_guidance` is annotated
  non-read-only and elicits confirmation of the exact text before writing,
  falling back to the host's own tool-approval prompt when the client offers
  no elicitation capability.
- **The server never touches git.** It writes a file and returns the absolute
  path; committing and pushing are out of band, done by whatever already has a
  shell open against the checkout.
- **`llm-shared` is not modified to suit this server.** No frontmatter is added
  to its documents; classification works from path conventions alone. An
  optional `mcp-index.json` override file is supported but is not required and
  is absent by default.
- Content refresh is a manual `git pull` in the mounted directory. The server
  detects changed files by mtime on each request, so no restart is needed.
- Dependencies are limited to the official MCP Go SDK and the standard
  library.
