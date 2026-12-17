// Package setup wires rexmux into the agent runtimes on this machine and
// takes it out again. Every change is printed; config files are backed up
// before they are edited; running it twice changes nothing the second time.
package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Runner runs an external command and returns its combined output.
type Runner func(ctx context.Context, name string, args ...string) (string, error)

// Exec is the Runner that runs real commands.
func Exec(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out), err
}

// Env is what setup acts on.
type Env struct {
	Exe       string    // the rexmux binary to register
	ClaudeDir string    // Claude Code's config dir
	CodexDir  string    // Codex's config dir; empty means CODEX_HOME, else ~/.codex
	Out       io.Writer // where changes are reported
	DryRun    bool
	Run       Runner
	LookPath  func(string) (string, error)
	Now       func() time.Time
}

// DefaultEnv reads the environment: CLAUDE_CONFIG_DIR, else ~/.claude.
func DefaultEnv(out io.Writer) (Env, error) {
	exe, err := Executable()
	if err != nil {
		return Env{}, err
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Env{}, err
		}
		dir = filepath.Join(home, ".claude")
	}
	return Env{Exe: exe, ClaudeDir: dir, Out: out, Run: Exec, LookPath: exec.LookPath, Now: time.Now}, nil
}

// Executable is the path to register for this binary: the rexmux on PATH
// when it is this same file (a package manager's stable link survives
// upgrades), else this binary's own path.
func Executable() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if onPath, err := exec.LookPath("rexmux"); err == nil {
		if abs, err := filepath.Abs(onPath); err == nil && sameFile(abs, self) {
			return abs, nil
		}
	}
	return self, nil
}

func sameFile(a, b string) bool {
	ia, err1 := os.Stat(a)
	ib, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ia, ib)
}

func (e Env) report(runtime, what, action string) {
	prefix := ""
	if e.DryRun && action != "unchanged" {
		prefix = "would be "
	}
	fmt.Fprintf(e.Out, "%-7s %-34s %s%s\n", runtime, what, prefix, action)
}

func (e Env) has(name string) bool {
	_, err := e.LookPath(name)
	return err == nil
}

// Install wires rexmux into every runtime found.
func Install(ctx context.Context, e Env) error {
	found := false
	if e.has("claude") {
		found = true
		if err := claudeInstall(ctx, e); err != nil {
			return fmt.Errorf("claude: %w", err)
		}
	}
	if e.has("codex") {
		found = true
		if err := codexInstall(ctx, e); err != nil {
			return fmt.Errorf("codex: %w", err)
		}
		fmt.Fprintln(e.Out, "codex   note: start Codex in Rex with `codex --no-daemon`; it gets replies with wait and other mail with inbox (no inbound wake yet)")
	}
	if !found {
		return errors.New("found neither claude nor codex on PATH")
	}
	return nil
}

// Remove takes out exactly what Install adds. Without rexmux wiring it
// changes nothing.
func Remove(ctx context.Context, e Env) error {
	if e.has("claude") {
		if err := claudeRemove(ctx, e); err != nil {
			return fmt.Errorf("claude: %w", err)
		}
	}
	if e.has("codex") {
		if err := codexRemove(ctx, e); err != nil {
			return fmt.Errorf("codex: %w", err)
		}
	}
	return nil
}

// writeWithBackup replaces path with data, first copying the old file to
// path.rexmux-backup-<time>. It reports the backup it made.
func (e Env) writeWithBackup(path string, old, data []byte, existed bool) (string, error) {
	if bytes.Equal(old, data) {
		return "", nil
	}
	backup := ""
	if existed {
		backup = path + ".rexmux-backup-" + e.Now().UTC().Format("20060102T150405Z")
		if err := os.WriteFile(backup, old, 0o600); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp := path + ".rexmux-tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return "", err
	}
	return backup, os.Rename(tmp, path)
}

func lines(s string) []string { return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") }
