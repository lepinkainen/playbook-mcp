# playbook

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
git clone https://github.com/lepinkainen/playbook
cd playbook
task build
```

The server needs a checkout of `llm-shared` to read:

```sh
git clone https://github.com/lepinkainen/llm-shared ~/projects/llm-shared
```

## Usage

`task install` registers the local stdio binary as **`playbook-dev`**, local
scope (this repo only) — a development affordance, not how the server is
normally used day to day. The production instance is a remote HTTP
deployment registered by hand as **`playbook`**, user scope; see
[Deploying to a VPS](#deploying-to-a-vps).

```sh
task install
```

or by hand:

```sh
claude mcp add playbook-dev --scope local -- \
  /path/to/playbook/build/playbook -root /path/to/llm-shared
```

Run it directly:

```sh
# stdio (default)
playbook -root /path/to/llm-shared

# streamable HTTP
playbook -transport http -addr 127.0.0.1:8080 -root /path/to/llm-shared

# writable, over stdio
playbook -root /path/to/llm-shared -write
```

`-root` may also be supplied as the `PLAYBOOK_ROOT` environment variable, and
`-addr` as `PLAYBOOK_ADDR` (default `127.0.0.1:8080`).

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

Every indexed file is also exposed as a resource at `playbook://<path>` — for
example `playbook://languages/go.md`. In Claude Code these are reachable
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

The HTTP transport runs as one instance on an **arm64** VPS, supervised by a
systemd *user* unit, reachable day to day over Tailscale and occasionally
over a public HTTPS funnel. This is the deployment that gets used daily; local
stdio (below) is for developing the server itself.

The checkout on the VPS is writable and the server runs with `-write`. Git is
entirely the operator's business — there is no sync timer, no commit/push
automation, no deploy key. `add_guidance` writes land uncommitted in the
checkout, same as anywhere else this server runs; `git commit`/`git push` in
that directory, by hand or by your own cron job, is what ships them.

### Deploying

```sh
task publish   # builds build/playbook-linux-arm64, uploads it, restarts the unit
```

`scripts/publish.sh` (invoked by the task) reads `$PUBLISH_DESTINATION`
(`user@host:bin/`), uploads atomically (`<path>.new` then `mv -f`), installs
`configs/systemd/playbook.service`, validates the checkout against the new
binary with `-check` before restarting, and dumps `journalctl` on a failed
restart.

### First-time setup on the VPS

```sh
mkdir -p ~/.config/playbook
cp configs/playbook.env.example ~/.config/playbook/env   # then edit it
chmod 600 ~/.config/playbook/env                         # holds the bearer token
loginctl enable-linger $(whoami)                          # survive logout, needs admin once
```

`~/.config/playbook/env` sets `PLAYBOOK_ADDR`, `PLAYBOOK_ROOT` and
`PLAYBOOK_TOKEN` (`openssl rand -hex 32`) — everything variable to this host,
so the unit itself never needs editing. The VPS runs other services, so pick
whatever port on `PLAYBOOK_ADDR` is actually free.

### Reaching it

**Private (the default): no proxy at all.** Set `PLAYBOOK_ADDR` to the
tailnet address directly — `100.x.y.z:PORT`, not `0.0.0.0`, which would also
bind any public interface the host has — and reach it at
`http://<host>.ts.net:PORT/mcp`. Tailscale is already WireGuard-encrypted, so
there's no TLS to add and nothing extra to run. The bearer token still
matters here: it's what distinguishes you from any other device on the
tailnet.

**Public, when Tailscale isn't available:**

```sh
tailscale funnel --bg --https=443 http://127.0.0.1:PORT
```

Public HTTPS on `<host>.ts.net` with no firewall port, DNS, or cert to manage.
Set `PLAYBOOK_ADDR` to `127.0.0.1:PORT` while funnel fronts it.

A custom domain via Caddy is possible but not shipped; point a `Caddyfile` at
`reverse_proxy 127.0.0.1:PORT` if you want one.

### Registering the client

Two handles, so a `task install` during development never shadows production:

- **`playbook`** — user scope, the remote deployment, registered by hand
  (the token shouldn't be baked into a repo task):
  ```sh
  claude mcp add --transport http playbook http://<host>.ts.net:PORT/mcp \
    --header "Authorization: Bearer $PLAYBOOK_TOKEN"
  ```
  Plain `http` is correct over the tailnet — the transport is already
  encrypted. Use `https://<host>.ts.net/mcp` instead when funnel is fronting
  it.
- **`playbook-dev`** — local scope, the stdio binary, registered by
  `task install` (see below). Applies only inside this repo, so tools read as
  `mcp__playbook-dev__*` while developing.

## Development

```sh
task test    # run tests
task lint    # gofmt, go vet, golangci-lint
task build   # test + lint + build to build/
task inspect # open the MCP Inspector against the stdio server
```

## Requirements

- Go 1.27+
- [go-task](https://taskfile.dev/) for the build tasks
- A local checkout of `llm-shared`

## License

MIT — see [LICENSE](LICENSE).
