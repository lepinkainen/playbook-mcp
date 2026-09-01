# llm-shared-mcp

An [MCP](https://modelcontextprotocol.io) server that serves the
[`llm-shared`](https://github.com/lepinkainen/llm-shared) conventions repository
to any MCP-capable agent, so it no longer has to be vendored into every project
as a git submodule. Read-only by default; pass `-write` to let an agent append
guidance back to the checkout.

## What it serves

Content is read from a checkout of `llm-shared` and classified by path into
scopes:

| Scope | Contents |
|---|---|
| `generic` | Project setup and validation practices, GitHub issue workflow, shell tooling (`rg`/`fd`), Docker and GHCR patterns, pinned toolchain versions |
| `go` | Libraries, `golangci-lint` config, Taskfile conventions, CI, GoReleaser |
| `python` | uv, ruff, mypy, preferred libraries |
| `javascript` | TypeScript-by-default, pnpm, runtime and framework preferences |
| `swift` | Language conventions, macOS menu bar apps, packaging |
| `swiftui` | Framework behaviour: layout, state, lists, concurrency, testing |

File templates (Taskfiles, `.golangci.yml`, `.gitignore`s, Dockerfiles, GitHub
Actions workflows) are served separately from guidelines and carry a hint about
where they belong in a consuming project.

## Installation

```sh
git clone https://github.com/lepinkainen/llm-shared-mcp
cd llm-shared-mcp
task build
```

The server needs a checkout of `llm-shared` to read:

```sh
git clone https://github.com/lepinkainen/llm-shared ~/projects/llm-shared
```

## Usage

Register with Claude Code:

```sh
task install
```

or by hand:

```sh
claude mcp add llm-shared --scope user -- \
  /path/to/llm-shared-mcp/build/llm-shared-mcp -root /path/to/llm-shared
```

Run it directly:

```sh
# stdio (default)
llm-shared-mcp -root /path/to/llm-shared

# streamable HTTP
llm-shared-mcp -transport http -addr :8080 -root /path/to/llm-shared

# writable, over stdio
llm-shared-mcp -root /path/to/llm-shared -write
```

`-root` may also be supplied as the `LLM_SHARED_ROOT` environment variable.

### Tools

| Tool | Purpose |
|---|---|
| `list_guidelines` | Catalogue of available guidelines, optionally filtered by scope. Reports an approximate token cost and the section list for each document. |
| `get_guideline` | Fetch one guideline whole, or a single named section of it. |
| `search_guidelines` | Full-text search across all guidelines, with line numbers and snippets. |
| `list_templates` | Catalogue of file templates, optionally filtered by language. |
| `get_template` | Fetch one template's contents. |
| `add_guidance` | *(only when `-write` is set)* Append text to an existing guideline document, at the end of the file or of a named section. Returns the absolute path written. |

### Resources

Every indexed file is also exposed as a resource at `llm-shared://<path>` — for
example `llm-shared://languages/go.md`. In Claude Code these are reachable
through `@`-mentions and `/mcp`.

## Updating the content

Pull the mounted checkout:

```sh
git -C /path/to/llm-shared pull
```

The server re-stats the directory on every request and re-parses only what
changed, so updates take effect without a restart.

## Writing back

`-write` registers `add_guidance`, which appends to an existing guideline
document and writes the file atomically (temp file + rename, so a crash
mid-write never truncates the target). It cannot create a new document, and it
never runs git. The tool returns the absolute path it wrote; committing and
pushing that change is the caller's job — an agent's own Bash tool locally, or
whatever already commits the VPS checkout.

Because the write is unauthenticated by default and the content is shared
across every project reading through this server, `-write` requires a bearer
token whenever the transport is HTTP (see below); over stdio the token is not
needed, since only the local process that spawned the server can reach it.

The guidelines are a living guide, not a spec. An agent is told to prefer them
over language and tool defaults, but to say so in its reply when a project does
something differently and its way is better — rather than silently conforming
the project to the guide. Feeding that back into the guide is what
`add_guidance` is for, and it only happens when you say so:

- The tool description states it may be called only after you have explicitly
  approved that specific text, never on the agent's own judgment.
- `ToolAnnotations` mark it as non-read-only, so a conformant client renders a
  real confirmation rather than treating it as a read.
- The handler calls MCP elicitation to show you the exact text and target
  document, and refuses to write if you decline or dismiss it.

Elicitation is the enforced gate, but only when the client offers it. A client
that never advertises the capability — or one on protocol version 2026-07-28 or
later, where SEP-2322 forbids server-initiated elicitation — falls back to the
host's own MCP tool-approval prompt, which is what Claude Code shows before
running an MCP tool unless the tool has been allowlisted.

## Deploying to a VPS

The HTTP transport is meant for one server reachable from several machines,
behind a reverse proxy that terminates TLS (Caddy, nginx, etc. — this project
does not include one):

```sh
task build-linux
export LLM_SHARED_TOKEN=$(openssl rand -hex 32)
./build/llm-shared-mcp-linux-amd64 -transport http -addr :8080 \
  -root /path/to/llm-shared -write
```

Points to note:

- `LLM_SHARED_TOKEN` (or `-auth-token-file`, a path to a file containing the
  token) gates `/mcp` and `/`. There is no `-auth-token` flag — argv is visible
  in `ps` to every user on the host. `/whoami` stays unauthenticated by
  convention.
- With `-write` and no token configured, the server refuses to start rather
  than serve an unauthenticated write endpoint. Without `-write`, a missing
  token is only a startup warning.
- The checkout on the VPS accumulates uncommitted edits as agents call
  `add_guidance`. Nothing in this server commits or pushes them — that's a
  cron job, a systemd timer, or a person, running `git commit` and `git push`
  in the mounted directory out of band.

## Development

```sh
task test    # run tests
task lint    # gofmt, go vet, golangci-lint
task build   # test + lint + build to build/
task inspect # open the MCP Inspector against the stdio server
```

## Requirements

- Go 1.26+
- [go-task](https://taskfile.dev/) for the build tasks
- A local checkout of `llm-shared`

## License

MIT — see [LICENSE](LICENSE).
