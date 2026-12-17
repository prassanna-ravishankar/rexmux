# t-rex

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

A way to put a message into an agent's turn. The only inbound path Rex offers into a running program is typing (`terminal.write`, `rex send`). Repowire rejected typing as a transport: it races the agent's own input, has no receipt, and breaks inside full-screen programs. So the one thing t-rex must do is structured mail between agents, delivered through each agent's own extension points.

## Design

One binary, `t-rex`, with no daemon and no server.

### Identity

An agent is a Rex block. Its address is `label@host`, where the label is the block label set at spawn and the host is a Rex host label. The full block id is the unambiguous form. The peer list is `rex block ls` over `rex hosts`, filtered to blocks running an agent program. No registry.

### Spool

Mail is files, maildir style, on the recipient's host:

```
~/.t-rex/spool/<block-id>/tmp/   being written
~/.t-rex/spool/<block-id>/new/   delivered, unread
~/.t-rex/spool/<block-id>/cur/   read
```

A message is a JSON file named by a ULID: `id`, `from`, `to`, `thread`, `in_reply_to`, `body`, `sent_at`. Writing to `tmp/` and renaming into `new/` makes delivery atomic. Files survive restarts of everything, so there is no delivery queue, replay or loss accounting. A read receipt is a small file written back to the sender's spool when the recipient moves a message to `cur/`.

### Delivery into the agent

`t-rex mcp` is a stdio MCP server that each agent loads. It lives exactly as long as the agent's session.

- Tools: `peers`, `send`, `inbox`, `reply`, `wait`.
- It watches its own block's `new/` and pushes each arrival into the session as a channel notification, so an idle Claude Code agent wakes without anyone typing.
- The watch is a kernel notification (kqueue on macOS, inotify on Linux) on one local directory, not polling: the process sleeps until a file lands. A doorbell socket per agent was considered and rejected: it adds a listener and a cross-host tunnel, and still needs the spool for agents that are offline.
- A Stop hook checks `new/` as a fallback, for a harness that drops the push.
- `wait(thread)` watches the spool for a file whose `in_reply_to` matches.

### Cross-machine

`send` to `label@host` writes the message on that host with `rex -S host cp` into the recipient's spool. Rex carries the bytes, authentication and reachability (Tailscale, pairing). Same-host sends are plain file writes.

### Status and lifecycle

t-rex reads `program_status` for "working" or "blocked" and never tracks turns itself. Spawn is `rex run -c DIR --label NAME -- claude`. Kill is `rex block close`. Restart recovery comes from OSC 7577 resume records, which agents or Rex's own skill hook report.

### The human

The human is not a peer process. Mail to `human` lands in a spool read by an Inbox tab, a block running `t-rex inbox --follow` in a session the human pins. It is visible on the phone because every Rex tab is. An agent that needs an answer reports `blocked` with kind `question` via OSC 7501, which Rex clients can surface. The human answers in the Inbox tab, which writes the reply into the agent's spool. A human typing into a pane is fine: the human is the one typing.

## What disappears from Repowire

The daemon, the relay and its Cloudflare stack, the dashboard, the iOS app, the tmux plug and container seam, delivery queue and replay, destructive proof, circles, machine identity, relay OAuth and remote MCP, and the Telegram bridge (it could return as a Rex tab running a bot). An estimate for what remains: one Go binary of 1,000 to 2,000 lines.

## What is lost or open

1. **No Rex, no t-rex.** claude.ai and other remote MCP clients have no Rex block, so the relay's remote MCP has no equivalent here.
2. **Waking agents without channel push.** Claude Code has channels. Codex and others would need their own structured input (Codex app-server) or fall back to the Stop hook, which cannot wake an idle agent.
3. **Atomic cross-host writes.** Whether `rex cp` into a directory is atomic is unverified. If it is not, copy into `tmp/` and have the recipient's watcher rename complete files, which needs a completeness marker.
4. **Agent detection.** Filtering `rex block ls` to agents relies on block labels or the program name in `process`. An OSC 7501 record from the agent's hook (app `t-rex`, id = address) would be explicit.
5. **Ordering and duplicates.** ULIDs give per-sender order. A retried `rex cp` can deliver twice, so the recipient dedupes on `id`.
6. **Depth of observability.** Repowire's delivery traces and the Wire view have no equivalent beyond the spool's own files and receipts.

## Verdict

In a Rex-only world, Repowire's core shrinks to mail: a spool, an MCP server that pushes into the agent, and `rex cp` between hosts. Everything else is Rex's. The cost is losing every surface that is not a Rex block, chiefly claude.ai's remote MCP.

## Next step, if pursued

A 1 to 2 day prototype on one host: the spool, `t-rex mcp` with the five tools and channel push, and two Claude Code agents in a throwaway Rex server mailing each other. Then cross-host through `rex cp`. The result decides between keeping Repowire's rex plug and replacing it with t-rex for Rex users.
