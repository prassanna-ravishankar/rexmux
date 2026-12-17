// Command rexmux is agent-to-agent mail for coding agents running in Rex.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/prassanna-ravishankar/rexmux/internal/claude"
	"github.com/prassanna-ravishankar/rexmux/internal/codex"
	"github.com/prassanna-ravishankar/rexmux/internal/mail"
	"github.com/prassanna-ravishankar/rexmux/internal/mcpserver"
	"github.com/prassanna-ravishankar/rexmux/internal/rex"
	"github.com/prassanna-ravishankar/rexmux/internal/setup"
	"github.com/prassanna-ravishankar/rexmux/internal/spool"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `rexmux: agent-to-agent mail for coding agents running in Rex.

Usage:
  rexmux setup [--remove] [--dry-run]
                                 wire rexmux into Claude Code and Codex, or take it out
  rexmux doctor                  check the wiring; exits non-zero on any failure
  rexmux mcp                     run the stdio MCP server (peers, send, inbox, reply, wait)
  rexmux peers                   list agents with a mailbox on this host
  rexmux send TO MESSAGE...      send mail from this block
  rexmux claude session-start    Claude Code SessionStart hook; starts the inbound adapter
  rexmux claude adapter          inbound adapter (started by the hook)
  rexmux claude settings         print Claude Code settings JSON (hook and tool permissions)
  rexmux claude mcp-config       print Claude Code MCP config JSON
  rexmux version, --version
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "rexmux:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return fmt.Errorf("no command")
	}
	office, err := newOffice()
	if err != nil {
		return err
	}
	switch cmd := strings.Join(args[:min(2, len(args))], " "); {
	case args[0] == "setup":
		fs := flag.NewFlagSet("setup", flag.ContinueOnError)
		fs.SetOutput(stderr)
		remove := fs.Bool("remove", false, "take out what setup added")
		dryRun := fs.Bool("dry-run", false, "print the changes without making them")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		env, err := setup.DefaultEnv(stdout)
		if err != nil {
			return err
		}
		env.DryRun = *dryRun
		if *remove {
			return setup.Remove(ctx, env)
		}
		return setup.Install(ctx, env)
	case args[0] == "doctor":
		env, err := setup.DefaultEnv(stdout)
		if err != nil {
			return err
		}
		return setup.Doctor(ctx, env, office.Spool, office.Self)
	case args[0] == "mcp":
		if codex.UnderSharedDaemon() {
			office.Self, office.SelfErr = "", codex.ErrSharedDaemon
		}
		if office.Self != "" {
			// Any runtime that loads the MCP server gets a mailbox, so it can
			// send and read mail even without an inbound adapter.
			if err := office.Spool.Open(office.Self); err != nil {
				return err
			}
		}
		return mcpserver.New(office, version).Run(ctx, &mcp.StdioTransport{})
	case args[0] == "peers":
		peers, err := office.Peers(ctx)
		if err != nil {
			return err
		}
		for _, p := range peers {
			fmt.Fprintf(stdout, "@%-20s %s  %s\n", p.Address(), p.ID, p.Session)
		}
		return nil
	case args[0] == "send":
		if len(args) < 3 {
			return fmt.Errorf("usage: rexmux send TO MESSAGE")
		}
		m, err := office.Send(ctx, args[1], strings.Join(args[2:], " "))
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, m.ID)
		return nil
	case cmd == "claude session-start":
		claude.SessionStart(ctx, stdin, stdout, stderr, office)
		return nil
	case cmd == "claude adapter":
		a, err := claude.AdapterFromEnv(office.Spool)
		if err != nil {
			return err
		}
		a.Log = log.New(stderr, "rexmux adapter: ", log.LstdFlags)
		a.Log.Printf("started for %s, agent pid %d", a.Block, a.AgentPID)
		return a.Run(ctx)
	case cmd == "claude settings":
		return printJSON(stdout, claudeSettings())
	case cmd == "claude mcp-config":
		return printJSON(stdout, map[string]any{"mcpServers": map[string]any{
			"rexmux": map[string]any{"command": exe(), "args": []string{"mcp"}},
		}})
	case args[0] == "version" || args[0] == "--version" || args[0] == "-v":
		fmt.Fprintln(stdout, version)
		return nil
	case args[0] == "help" || args[0] == "-h" || args[0] == "--help":
		fmt.Fprint(stdout, usage)
		return nil
	default:
		fmt.Fprint(stderr, usage)
		return fmt.Errorf("unknown command %q", strings.Join(args, " "))
	}
}

func newOffice() (mail.Office, error) {
	s, err := spool.Default()
	if err != nil {
		return mail.Office{}, err
	}
	return mail.Office{Spool: s, Dir: rex.CLI{}, Self: os.Getenv("REX_BLOCK")}, nil
}

func claudeSettings() map[string]any {
	return map[string]any{
		"hooks": map[string]any{"SessionStart": []any{map[string]any{
			"hooks": []any{map[string]any{"type": "command", "command": setup.HookCommand(exe())}},
		}}},
		"permissions": map[string]any{"allow": []string{"mcp__rexmux__*"}},
	}
}

func exe() string {
	p, err := setup.Executable()
	if err != nil {
		return "rexmux"
	}
	return p
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
