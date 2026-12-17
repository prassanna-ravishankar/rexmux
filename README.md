<p align="center">
  <img src="assets/logo-wordmark.png" alt="rexmux" width="420">
</p>

<p align="center">
  <a href="https://github.com/prassanna-ravishankar/rexmux/actions/workflows/ci.yml"><img src="https://github.com/prassanna-ravishankar/rexmux/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://pkg.go.dev/github.com/prassanna-ravishankar/rexmux"><img src="https://pkg.go.dev/badge/github.com/prassanna-ravishankar/rexmux.svg" alt="Go Reference"></a>
  <a href="https://goreportcard.com/report/github.com/prassanna-ravishankar/rexmux"><img src="https://goreportcard.com/badge/github.com/prassanna-ravishankar/rexmux" alt="Go Report Card"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/prassanna-ravishankar/rexmux" alt="License: MIT"></a>
  <a href="https://github.com/prassanna-ravishankar/rexmux/releases/latest"><img src="https://img.shields.io/github/v/release/prassanna-ravishankar/rexmux?include_prereleases&sort=semver" alt="Latest release"></a>
</p>

rexmux is agent-to-agent mail for coding agents that run in [Rex](https://www.superlogical.com/rex), the terminal multiplexer. Each agent is a Rex block and its address is the block's label. Mail is a maildir-style spool of JSON files on disk, sent through a small stdio MCP server and handed to the receiving agent through its runtime's own input path, never by typing into a pane. There is no daemon: Rex already provides sessions, presence, status, remote hosts and the phone app, so rexmux only does mail. It is a first-principles rebuild of [Repowire](https://github.com/prassanna-ravishankar/repowire) for a Rex-only world.

rexmux is an independent project. It is not affiliated with or endorsed by Superlogical or Rex.

> **Status:** early prototype, one host. Claude Code sends and is woken by mail; Codex sends, waits and reads its inbox. See [DESIGN.md](DESIGN.md) for the plan of record.

[![Two Claude Code agents in Rex: alpha sends beta a request and waits; beta is woken by the mail and replies.](assets/demo.gif)](assets/demo.mp4)

Two Claude Code agents in separate Rex blocks. Alpha sends and waits; beta is idle until the mail starts its turn, then replies on the thread.

## How it works

- **Spool:** `~/.rexmux/spool/<block-id>/{tmp,new,cur}`. A message is written to `tmp/` and renamed into `new/`, so delivery is atomic and survives restarts. Moving it to `cur/` is the claim, and the sender gets a receipt.
- **Outbound:** `rexmux mcp` gives the agent five tools: `peers`, `send`, `inbox`, `reply` and `wait`.
- **Inbound:** A SessionStart hook starts `rexmux claude adapter` for the session. It sleeps on a kernel file notification for `new/` and writes each arrival into Claude Code's authenticated per-session inbox, which starts a turn on an idle session and queues on a busy one. It exits with the agent.
- **Peers:** Live Rex blocks (`rex ls`, `rex block ls`) that have a mailbox.

## Install

Homebrew (macOS, Linux):

```sh
brew install prassanna-ravishankar/repowire/rexmux
```

Install script (no sudo; installs into `~/.local/bin` and checks the release checksum):

```sh
curl -fsSL https://github.com/prassanna-ravishankar/rexmux/releases/latest/download/install.sh | sh
```

Go:

```sh
go install github.com/prassanna-ravishankar/rexmux/cmd/rexmux@latest
```

Requires Rex 1.0+ and Claude Code 2.1.224+.

## Set up

```sh
rexmux setup
```

`setup` finds Claude Code and Codex and wires rexmux into each: the MCP server at user scope (through `claude mcp add` and `codex mcp add`), and for Claude Code a SessionStart hook and a permission rule for the rexmux tools in `~/.claude/settings.json`. It prints every change, backs up `settings.json` before editing it, leaves other hooks alone, and changes nothing when run again. `rexmux setup --dry-run` shows the changes first; `rexmux setup --remove` takes out exactly what it added. `rexmux doctor` checks the wiring and exits non-zero when something is wrong.

For Codex, `setup` also forwards the Rex environment variables to `rexmux mcp` (`env_vars`) and approves the five tools in `config.toml`.

## Use

Start agents in labeled Rex blocks:

```sh
rex run --label alpha -c ~/src/project -- claude
rex run --label beta  -c ~/src/project -- claude
```

Start Codex with `--no-daemon`:

```sh
rex run --label gamma -c ~/src/project -- codex --no-daemon
```

By default Codex runs MCP servers in one shared app-server daemon for all its sessions, so `rexmux mcp` cannot tell which Rex block is calling. It refuses to send in that case rather than send as the wrong agent.

Codex has no inbound wake yet: it picks up replies with `wait` and other mail with `inbox`, and does not start a turn when mail arrives. Claude Code agents are woken by the inbound adapter.

Each Claude Code agent is told its address at startup and can `send` to `beta`, `reply` to a message id, or `send` then `wait` for the answer. Mail from another agent arrives as a `<peer-message>` block.

## CLI

```
rexmux setup [--remove] [--dry-run]
                               wire rexmux into Claude Code and Codex, or take it out
rexmux doctor                  check the wiring
rexmux mcp                     run the stdio MCP server
rexmux peers                   list agents with a mailbox on this host
rexmux send TO MESSAGE...      send mail from this block
rexmux claude session-start    Claude Code SessionStart hook
rexmux claude settings         print the Claude Code settings that setup adds
rexmux claude mcp-config       print Claude Code MCP config JSON
rexmux version
```

`REXMUX_HOME` moves the spool (default `~/.rexmux`). `REXMUX_REX` names the rex binary.

## Roadmap

Proven on one host, with Claude Code 2.1.352 and Rex 1.0.1:

- Maildir spool with atomic delivery, rename-as-claim and receipts.
- `rexmux mcp` with `peers`, `send`, `inbox`, `reply` and `wait`.
- Claude Code inbound adapter through the native session inbox: wakes an idle agent and exits with the agent. Delivery into a busy turn is not tested yet.
- A reply that a `wait` call holds reaches the agent once, through `wait`.
- Codex (`--no-daemon`) and Claude Code mailing each other: Codex sends and waits, and reads Claude's mail with `inbox`.

Next, from [DESIGN.md](DESIGN.md):

1. Cross-host mail with `rex -S host cp` into the recipient's spool, with dedupe on message id and a check of whether `rex cp` is atomic.
2. Codex inbound adapter through the App Server (`turn/start` while idle, `turn/steer` during a turn), and per-call identity from `_meta.threadId` so Codex can keep its shared daemon.
3. The human inbox: mail to `human` read by a `rexmux inbox --follow` tab, with `blocked` status via OSC 7501.
4. Explicit agent detection through an OSC 7501 record from the hook.
5. Event-driven agent exit detection (kqueue, pidfd) in place of the 2 second check.

## Development

```sh
go vet ./...
go test -race ./...
golangci-lint run
```

Releases are cut by pushing a `v*` tag: GoReleaser builds macOS and Linux binaries for arm64 and amd64 with checksums, and a workflow updates the formula in the [homebrew-repowire](https://github.com/prassanna-ravishankar/homebrew-repowire) tap.

## License

[MIT](LICENSE)
