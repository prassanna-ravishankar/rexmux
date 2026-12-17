package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/prassanna-ravishankar/rexmux/internal/claude"
	"github.com/prassanna-ravishankar/rexmux/internal/rex"
	"github.com/prassanna-ravishankar/rexmux/internal/spool"
)

// MinClaude is the first Claude Code release with the native session inbox.
var MinClaude = [3]int{2, 1, 224}

type status int

const (
	ok status = iota
	warn
	fail
)

func (s status) String() string { return [...]string{"ok  ", "warn", "FAIL"}[s] }

// Doctor checks the wiring and reports each check. It returns an error when
// any check failed; warnings alone pass.
func Doctor(ctx context.Context, e Env, s spool.Spool, block string) error {
	failed := 0
	check := func(st status, what, detail string) {
		if st == fail {
			failed++
		}
		if detail != "" {
			what += ": " + detail
		}
		fmt.Fprintf(e.Out, "%s  %s\n", st, what)
	}

	if out, err := e.Run(ctx, rex.Binary(), "--autostart=false", "whoami", "--json"); err != nil {
		check(fail, "rex server", firstLine(out, err))
	} else {
		var who struct {
			Version string `json:"rex_version"`
		}
		_ = json.Unmarshal([]byte(out), &who)
		check(ok, "rex server", "reachable, rex "+who.Version)
	}
	if block == "" {
		check(warn, "Rex block", "REX_BLOCK is unset; agents must run inside Rex blocks")
	} else {
		check(ok, "Rex block", block)
	}

	if err := spoolWritable(s); err != nil {
		check(fail, "spool", err.Error())
	} else {
		check(ok, "spool", s.Root)
	}

	hasClaude, hasCodex := e.has("claude"), e.has("codex")
	if !hasClaude && !hasCodex {
		check(fail, "runtimes", "found neither claude nor codex on PATH")
	}
	if hasClaude {
		out, err := e.Run(ctx, "claude", "--version")
		v, perr := parseVersion(out)
		switch {
		case err != nil || perr != nil:
			check(fail, "claude version", firstLine(out, err))
		case less(v, MinClaude):
			check(fail, "claude version", fmt.Sprintf("%d.%d.%d; the native inbox needs %d.%d.%d or newer", v[0], v[1], v[2], MinClaude[0], MinClaude[1], MinClaude[2]))
		default:
			check(ok, "claude version", fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]))
		}
		out, err = e.Run(ctx, "claude", "mcp", "get", "rexmux")
		switch {
		case err != nil || !strings.Contains(out, "User config"):
			check(fail, "claude MCP server", "not registered; run rexmux setup")
		case !strings.Contains(out, "Command: "+e.Exe):
			check(fail, "claude MCP server", "registered for another binary; run rexmux setup")
		default:
			check(ok, "claude MCP server", "user scope")
		}
		installed, other, err := ClaudeHookInstalled(e.ClaudeDir, e.Exe)
		switch {
		case err != nil:
			check(fail, "claude SessionStart hook", err.Error())
		case installed:
			check(ok, "claude SessionStart hook", e.settingsPath())
		case other != "":
			check(fail, "claude SessionStart hook", "points at another binary ("+other+"); run rexmux setup")
		default:
			check(fail, "claude SessionStart hook", "missing; run rexmux setup")
		}
	}
	if hasCodex {
		m, present := codexGet(ctx, e)
		switch {
		case !present:
			check(fail, "codex MCP server", "not registered; run rexmux setup")
		case m.Transport.Command != e.Exe:
			check(fail, "codex MCP server", "registered for another binary; run rexmux setup")
		default:
			if err := codexWired(e, m); err != nil {
				check(fail, "codex MCP server", err.Error())
			} else {
				check(ok, "codex MCP server", "env_vars forwarded, tools approved")
			}
		}
	}

	if block != "" && s.Exists(block) {
		if claude.AdapterRunning(s, block) {
			check(ok, "inbound adapter", "running for this block")
		} else {
			check(warn, "inbound adapter", "not running for this block; it starts with the agent's session")
		}
	}

	if failed > 0 {
		return fmt.Errorf("%d check(s) failed", failed)
	}
	return nil
}

func spoolWritable(s spool.Spool) error {
	if err := os.MkdirAll(s.Root, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Root, ".doctor-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

// parseVersion reads the first x.y.z in s, as in "2.1.352 (Claude Code)".
func parseVersion(s string) ([3]int, error) {
	var v [3]int
	for _, field := range strings.Fields(s) {
		parts := strings.SplitN(strings.TrimPrefix(field, "v"), ".", 3)
		if len(parts) != 3 {
			continue
		}
		okAll := true
		for i, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil {
				okAll = false
				break
			}
			v[i] = n
		}
		if okAll {
			return v, nil
		}
	}
	return v, fmt.Errorf("no version in %q", strings.TrimSpace(s))
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func firstLine(out string, err error) string {
	if l := strings.TrimSpace(lines(out)[0]); l != "" {
		return l
	}
	if err != nil {
		return err.Error()
	}
	return "failed"
}
