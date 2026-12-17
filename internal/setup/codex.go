package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// CodexEnvVars are forwarded from the Codex session to `rexmux mcp`. Codex
// starts MCP servers with a scrubbed environment, and rexmux needs the
// block it runs in and the Rex server to reach.
var CodexEnvVars = []string{"REX_BLOCK", "REX_SERVER", "REX_RUNTIME_DIR", "REX_BIN_DIR", "REXMUX_HOME"}

// codexTools are approved so Codex runs them without asking.
var codexTools = []string{"peers", "send", "inbox", "reply", "wait"}

const codexTable = "[mcp_servers.rexmux]"

// codexMCP is the part of `codex mcp get --json` setup reads.
type codexMCP struct {
	Transport struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
		EnvVars []string `json:"env_vars"`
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

func (e Env) codexConfigPath() string {
	if e.CodexDir != "" {
		return filepath.Join(e.CodexDir, "config.toml")
	}
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return filepath.Join(dir, "config.toml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex", "config.toml")
}

// codexInstall registers the MCP server through the codex CLI, which owns
// config.toml, then adds what that CLI cannot: the forwarded environment
// variables and the tool approvals.
func codexInstall(ctx context.Context, e Env) error {
	m, present := codexGet(ctx, e)
	current := present && m.Transport.Command == e.Exe && strings.Join(m.Transport.Args, " ") == "mcp"
	what := "MCP server rexmux"
	if current {
		e.report("codex", what, "unchanged")
	} else {
		if !e.DryRun {
			if present {
				if out, err := e.Run(ctx, "codex", "mcp", "remove", "rexmux"); err != nil {
					return fmt.Errorf("codex mcp remove: %v: %s", err, strings.TrimSpace(out))
				}
			}
			if out, err := e.Run(ctx, "codex", "mcp", "add", "rexmux", "--", e.Exe, "mcp"); err != nil {
				return fmt.Errorf("codex mcp add: %v: %s", err, strings.TrimSpace(out))
			}
		}
		action := "added"
		if present {
			action = "updated"
		}
		e.report("codex", what, action)
	}
	if e.DryRun && !current {
		e.report("codex", "env_vars and tool approvals", "added")
		return nil
	}
	return e.patchCodexConfig()
}

func codexRemove(ctx context.Context, e Env) error {
	if _, present := codexGet(ctx, e); !present {
		e.report("codex", "MCP server rexmux", "unchanged")
		return nil
	}
	if !e.DryRun {
		// codex mcp remove also drops the env_vars and tool tables.
		if out, err := e.Run(ctx, "codex", "mcp", "remove", "rexmux"); err != nil {
			return fmt.Errorf("codex mcp remove: %v: %s", err, strings.TrimSpace(out))
		}
	}
	e.report("codex", "MCP server rexmux", "removed")
	return nil
}

// patchCodexConfig adds env_vars to the rexmux table and an approval table
// per tool, editing only those lines.
func (e Env) patchCodexConfig() error {
	path := e.codexConfigPath()
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	next, changed, err := patchCodexTOML(string(old))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(changed) == 0 {
		e.report("codex", "config.toml", "unchanged")
		return nil
	}
	for _, c := range changed {
		e.report("codex", c, "added")
	}
	if e.DryRun {
		return nil
	}
	backup, err := e.writeWithBackup(path, old, []byte(next), true)
	if err != nil {
		return err
	}
	if backup != "" {
		fmt.Fprintf(e.Out, "codex   backup: %s\n", backup)
	}
	return nil
}

func patchCodexTOML(doc string) (string, []string, error) {
	ls := strings.Split(doc, "\n")
	start := slices.Index(ls, codexTable)
	if start < 0 {
		return "", nil, errors.New("no " + codexTable + " table")
	}
	end := len(ls)
	for i := start + 1; i < len(ls); i++ {
		if strings.HasPrefix(strings.TrimSpace(ls[i]), "[") {
			end = i
			break
		}
	}
	var changed []string
	hasEnv := false
	for _, l := range ls[start+1 : end] {
		if strings.HasPrefix(strings.TrimSpace(l), "env_vars") {
			hasEnv = true
		}
	}
	if !hasEnv {
		quoted := make([]string, len(CodexEnvVars))
		for i, v := range CodexEnvVars {
			quoted[i] = `"` + v + `"`
		}
		ls = slices.Insert(ls, start+1, "env_vars = ["+strings.Join(quoted, ", ")+"]")
		changed = append(changed, "env_vars for rexmux")
	}
	var add []string
	for _, t := range codexTools {
		header := "[mcp_servers.rexmux.tools." + t + "]"
		if !slices.Contains(ls, header) {
			add = append(add, "", header, `approval_mode = "approve"`)
			changed = append(changed, "approve tool "+t)
		}
	}
	out := strings.Join(ls, "\n")
	if len(add) > 0 {
		out = strings.TrimRight(out, "\n") + "\n" + strings.Join(add, "\n") + "\n"
	}
	return out, changed, nil
}

// codexWired reports whether config.toml forwards the environment and
// approves the tools.
func codexWired(e Env, m codexMCP) error {
	for _, v := range []string{"REX_BLOCK", "REX_SERVER"} {
		if !slices.Contains(m.Transport.EnvVars, v) {
			return fmt.Errorf("env_vars does not forward %s; run rexmux setup", v)
		}
	}
	data, err := os.ReadFile(e.codexConfigPath())
	if err != nil {
		return err
	}
	for _, t := range codexTools {
		if !strings.Contains(string(data), "[mcp_servers.rexmux.tools."+t+"]") {
			return fmt.Errorf("tool %s is not approved; run rexmux setup", t)
		}
	}
	return nil
}
