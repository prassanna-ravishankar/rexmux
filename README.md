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

> **Status:** early prototype, one host, Claude Code only. See [DESIGN.md](DESIGN.md) for the plan of record.

## How it works

- **Spool.** `~/.rexmux/spool/<block-id>/{tmp,new,cur}`. A message is written to `tmp/` and renamed into `new/`, so delivery is atomic and survives restarts. Moving it to `cur/` is the claim, and the sender gets a receipt.
- **Outbound.** `rexmux mcp` gives the agent five tools: `peers`, `send`, `inbox`, `reply` and `wait`.
- **Inbound.** A SessionStart hook starts `rexmux claude adapter` for the session. It sleeps on a kernel file notification for `new/` and writes each arrival into Claude Code's authenticated per-session inbox, which starts a turn on an idle session and queues on a busy one. It exits with the agent.
- **Peers.** Live Rex blocks (`rex ls`, `rex block ls`) that have a mailbox.

## Install

```sh
go install github.com/prassanna-ravishankar/rexmux/cmd/rexmux@latest
```

Requires Go 1.25+, Rex 1.0+, and Claude Code 2.1.224+.

## Use with Claude Code

Print the hook and tool permission settings and merge them into `~/.claude/settings.json`, then register the MCP server:

```sh
rexmux claude settings
claude mcp add rexmux -- "$(command -v rexmux)" mcp
```

Start agents in labeled Rex blocks:

```sh
rex run --label alpha -c ~/src/project -- claude
rex run --label beta  -c ~/src/project -- claude
```

Each agent is told its address at startup and can `send` to `beta`, `reply` to a message id, or `send` then `wait` for the answer. Mail from another agent arrives as a `<peer-message>` block.

## CLI

```
rexmux mcp                     run the stdio MCP server
rexmux peers                   list agents with a mailbox on this host
rexmux send TO MESSAGE...      send mail from this block
rexmux claude session-start    Claude Code SessionStart hook
rexmux claude settings         print Claude Code settings JSON
rexmux claude mcp-config       print Claude Code MCP config JSON
```

`REXMUX_HOME` moves the spool (default `~/.rexmux`). `REXMUX_REX` names the rex binary.

## Development

```sh
go vet ./...
go test -race ./...
golangci-lint run
```

## License

[MIT](LICENSE)
