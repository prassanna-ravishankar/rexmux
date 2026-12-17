package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// codexMCP is the part of `codex mcp get --json` setup reads.
type codexMCP struct {
	Transport struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	} `json:"transport"`
}

func codexGet(ctx context.Context, e Env) (codexMCP, bool) {
	var m codexMCP
	out, err := e.Run(ctx, "codex", "mcp", "get", "rexmux", "--json")
	if err != nil || json.Unmarshal([]byte(out), &m) != nil {
		return m, false
	}
	return m, true
}

func codexInstall(ctx context.Context, e Env) error { return codexMCPSet(ctx, e, true) }

func codexRemove(ctx context.Context, e Env) error { return codexMCPSet(ctx, e, false) }

// codexMCPSet registers (or removes) the MCP server through the codex CLI,
// which owns config.toml.
func codexMCPSet(ctx context.Context, e Env, want bool) error {
	m, present := codexGet(ctx, e)
	current := present && m.Transport.Command == e.Exe && strings.Join(m.Transport.Args, " ") == "mcp"
	what := "MCP server rexmux"
	if (want && current) || (!want && !present) {
		e.report("codex", what, "unchanged")
		return nil
	}
	if present && !e.DryRun {
		if out, err := e.Run(ctx, "codex", "mcp", "remove", "rexmux"); err != nil {
			return fmt.Errorf("codex mcp remove: %v: %s", err, strings.TrimSpace(out))
		}
	}
	if want && !e.DryRun {
		if out, err := e.Run(ctx, "codex", "mcp", "add", "rexmux", "--", e.Exe, "mcp"); err != nil {
			return fmt.Errorf("codex mcp add: %v: %s", err, strings.TrimSpace(out))
		}
	}
	action := "removed"
	if want {
		action = "added"
		if present {
			action = "updated"
		}
	}
	e.report("codex", what, action)
	return nil
}
