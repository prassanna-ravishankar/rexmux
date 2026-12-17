# rexmux

A thought experiment: Repowire rebuilt from first principles for a world where every agent runs in Rex.

Status: design note, no code. Written 2026-12-17 against Rex 1.0.1 (API revision 31), read from `rex api list` on a throwaway server.

## Premise

Repowire exists to let coding agents talk to each other and to a human, across machines, with the human reachable from a phone. Most of its code is infrastructure that a multiplexer with a server, a mobile app and multi-machine reach already has. If Rex is the only place agents live, the question is what is left for Repowire to do.

## What Rex already provides

| Need | Repowire today | Rex primitive |
| --- | --- | --- |
| Where an agent lives | tmux plug, container seam | sessions, windows, blocks; `rex run`, `session.new_window` |
| Agent identity | peer id, ws-hook registration | `REX_BLOCK` (a block id names its session too) and block labels |
| Grouping | circles | Rex sessions |
| Is it working or waiting | turn tracking via hooks | `program_status` (OSC 7501: working, blocked with kind permission, question or auth) |
| Kill, restart, liveness | destructive proof, restart, lazy repair | `block.close`, `process`, `rex wait`, server `instance_id` |
| Coming back after a restart | lost bindings, respawn records | `program_resume_records` (OSC 7577) |
| Other machines | relay tunnel, machine identity | hosts (`rex -S host`), home host list, built-in Tailscale |
| Phone access | relay, dashboard, iOS app, Telegram | Rex mobile app via `server.pairing.*` |
| Watching changes | daemon event bus | `rex events`, `session.attach` |
| Moving files | not covered | `rex cp`, fs blocks |

## What Rex does not provide

A way to put a message into an agent's turn. The only inbound path Rex offers into a running program is typing (`terminal.write`, `rex send`). Repowire rejected typing as a transport: it races the agent's own input, has no receipt, and breaks inside full-screen programs. So the one thing rexmux must do is structured mail between agents, delivered through each agent's own extension points.

## Design

One binary, `rexmux`, with no daemon and no server of its own.

### Identity

An agent is a Rex block. Its address is `label@host`, where the label is the block label set at spawn and the host is a Rex host label. The full block id is the unambiguous form. The peer list is `rex block ls` over `rex hosts`, filtered to blocks running an agent program. No registry.

### Spool

Mail is files, maildir style, on the recipient's host:

```
~/.rexmux/spool/<block-id>/tmp/   being written
~/.rexmux/spool/<block-id>/new/   delivered, unread
~/.rexmux/spool/<block-id>/cur/   read
```

A message is a JSON file named by a ULID: `id`, `from`, `to`, `thread`, `in_reply_to`, `body`, `sent_at`. Writing to `tmp/` and renaming into `new/` makes delivery atomic. Files survive restarts of everything, so there is no delivery queue, replay or loss accounting. A read receipt is a small file written back to the sender's spool when the recipient moves a message to `cur/`.

### Delivery into the agent

MCP alone cannot wake an agent: the agent calls tools, and a server notification does not start a turn. So delivery has two parts per runtime.

- **Outbound: `rexmux mcp`,** a stdio MCP server each agent loads, with `peers`, `send`, `inbox`, `reply` and `wait`. `wait(thread)` watches the spool for a file whose `in_reply_to` matches.
- **Inbound: a runtime adapter** that watches the block's `new/` and hands each arrival to the harness through its own input path:
  - Claude Code (2.1.224+): a hook-side process writes into Claude's authenticated per-session native inbox, which starts a turn on an idle session and queues on a busy one. This is the path Repowire uses today. Claude Code Channels (an MCP capability) is an experimental, opt-in alternative.
  - Codex: the App Server bridge, `turn/start` while idle and `turn/steer` during a turn.
  - A harness with neither falls back to a Stop hook that hands over mail at the end of a turn. It cannot wake an idle agent.
- The watch is a kernel notification (kqueue on macOS, inotify on Linux) on one local directory, not polling: the adapter sleeps until a file lands. A doorbell socket per agent was considered and rejected: it adds a listener and a cross-host tunnel, and still needs the spool for agents that are offline.

### Cross-machine

`send` to `label@host` writes the message on that host with `rex -S host cp` into the recipient's spool. Rex carries the bytes, authentication and reachability (Tailscale, pairing). Same-host sends are plain file writes.

### Status and lifecycle

rexmux reads `program_status` for "working" or "blocked" and never tracks turns itself. Spawn is `rex run -c DIR --label NAME -- claude`. Kill is `rex block close`. Restart recovery comes from OSC 7577 resume records, which agents or Rex's own skill hook report.

### No daemon

The Rex server is the only long-running process. What a Repowire daemon does today maps as follows:

| Daemon job today | In rexmux |
| --- | --- |
| Hold mail for an agent that is not running | The spool on disk; delivered when the agent starts |
| Wake an agent | The inbound adapter, started by the agent's own hook and exiting with it |
| Presence and status | `rex block ls` and `program_status` |
| Cross-machine routing | `rex cp` to the recipient's host |
| Spawn, kill, restart | Rex |
| Scheduled and timed mail, chat bridges | Ordinary Rex blocks in a `system` session, so Rex restarts them (OSC 7577) and they are visible on every client, including the phone |

The daemon is where Repowire's hardest bugs have lived (delivery queues, replay, restart, liveness). Removing it removes that class.

### The human

The human is not a peer process. Mail to `human` lands in a spool read by an Inbox tab, a block running `rexmux inbox --follow` in a session the human pins. It is visible on the phone because every Rex tab is. An agent that needs an answer reports `blocked` with kind `question` via OSC 7501, which Rex clients can surface. The human answers in the Inbox tab, which writes the reply into the agent's spool. A human typing into a pane is fine: the human is the one typing.

## What disappears from Repowire

The daemon, the relay and its Cloudflare stack, the dashboard, the iOS app, the tmux plug and container seam, delivery queue and replay, destructive proof, circles, machine identity, relay OAuth and remote MCP, and the Telegram bridge (it could return as a Rex tab running a bot). An estimate for what remains: one Go binary of 1,000 to 2,000 lines.

### Installation

`rexmux setup` registers the MCP server through each runtime's own CLI and adds the Claude Code SessionStart hook to `settings.json`; `rexmux setup --remove` reverses it. There is no Claude Code plugin: hooks plus MCP through `setup` are simpler, and Repowire has just retired its plugin. The long-term home for this wiring is Rex itself, since `rex skill setup` already configures agents for Rex and could install rexmux alongside it. That is a proposal for the Rex team, not something rexmux will build.

## What is lost or open

1. **No Rex, no rexmux:** claude.ai and other remote MCP clients have no Rex block, so the relay's remote MCP has no equivalent here.
2. **One adapter per runtime:** Waking an agent needs its harness's own input path (Claude's native session inbox, Codex App Server). Each new runtime needs an adapter; one without such a path gets mail only at the end of its turns.
3. **Atomic cross-host writes:** Whether `rex cp` into a directory is atomic is unverified. If it is not, copy into `tmp/` and have the recipient's watcher rename complete files, which needs a completeness marker.
4. **Agent detection:** Filtering `rex block ls` to agents relies on block labels or the program name in `process`. An OSC 7501 record from the agent's hook (app `rexmux`, id = address) would be explicit.
5. **Ordering and duplicates:** ULIDs give per-sender order. A retried `rex cp` can deliver twice, so the recipient dedupes on `id`.
6. **Depth of observability:** Repowire's delivery traces and the Wire view have no equivalent beyond the spool's own files and receipts.

## Verdict

In a Rex-only world, Repowire's core shrinks to mail: a spool, an outbound MCP server, a small inbound adapter per runtime, and `rex cp` between hosts. Everything else is Rex's, except the per-runtime inbound adapters, which are the part of Repowire that survives. The cost is losing every surface that is not a Rex block, chiefly claude.ai's remote MCP.

## Next step, if pursued

A 1 to 2 day prototype on one host: the spool, `rexmux mcp` with the five tools and the Claude Code inbound adapter, and two Claude Code agents in a throwaway Rex server mailing each other. Then cross-host through `rex cp`. The result decides between keeping Repowire's rex plug and replacing it with rexmux for Rex users.
