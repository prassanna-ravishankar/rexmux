package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeCLIs stands in for the claude and codex CLIs' MCP registries. The
// codex registry is config.toml itself, as with the real CLI.
type fakeCLIs struct {
	claude, codex map[string]string // name -> command
	codexConfig   string
	calls         []string
}

func (f *fakeCLIs) codexTOML() string {
	data, _ := os.ReadFile(f.codexConfig)
	return string(data)
}

func (f *fakeCLIs) run(_ context.Context, name string, args ...string) (string, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	reg := f.claude
	if name == "codex" {
		reg = f.codex
	}
	switch {
	case len(args) >= 3 && args[1] == "get":
		cmd, ok := reg["rexmux"]
		if !ok {
			return "not found", errors.New("exit 1")
		}
		if name == "codex" {
			env := "[]"
			if strings.Contains(f.codexTOML(), `env_vars = ["REX_BLOCK", "REX_SERVER"`) {
				env = `["REX_BLOCK","REX_SERVER"]`
			}
			return `{"transport":{"command":"` + cmd + `","args":["mcp"],"env_vars":` + env + `}}`, nil
		}
		return "rexmux:\n  Scope: User config\n  Command: " + cmd + "\n  Args: mcp\n", nil
	case args[1] == "add":
		reg["rexmux"] = args[len(args)-2]
		if name == "codex" {
			doc := f.codexTOML() + "\n[mcp_servers.rexmux]\ncommand = \"" + reg["rexmux"] + "\"\nargs = [\"mcp\"]\n"
			_ = os.WriteFile(f.codexConfig, []byte(doc), 0o600)
		}
	case args[1] == "remove":
		delete(reg, "rexmux")
		if name == "codex" {
			doc := f.codexTOML()
			if i := strings.Index(doc, "\n[mcp_servers.rexmux]"); i >= 0 {
				_ = os.WriteFile(f.codexConfig, []byte(strings.TrimRight(doc[:i], "\n")+"\n"), 0o600)
			}
		}
	}
	return "", nil
}

func (f *fakeCLIs) mutations() int {
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c, " add ") || strings.Contains(c, " remove ") {
			n++
		}
	}
	return n
}

const existing = `{
  "model": "opus",
  "hooks": {
    "SessionStart": [
      {
        "matcher": "startup",
        "hooks": [
          {
            "type": "command",
            "command": "other-tool session"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "other-tool stop"
          }
        ]
      }
    ]
  },
  "permissions": {
    "allow": [
      "Bash(ls:*)"
    ]
  }
}
`

func testEnv(t *testing.T, cli *fakeCLIs, out *bytes.Buffer) Env {
	t.Helper()
	codexDir := t.TempDir()
	cli.codexConfig = filepath.Join(codexDir, "config.toml")
	if err := os.WriteFile(cli.codexConfig, []byte("model = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return Env{
		Exe: "/opt/bin/rexmux", ClaudeDir: t.TempDir(), CodexDir: codexDir, Out: out, Run: cli.run,
		LookPath: func(string) (string, error) { return "/usr/bin/x", nil },
		Now:      func() time.Time { return time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC) },
	}
}

func newCLIs() *fakeCLIs { return &fakeCLIs{claude: map[string]string{}, codex: map[string]string{}} }

func TestInstallKeepsOtherHooksAndRemoveRestores(t *testing.T) {
	cli, out := newCLIs(), &bytes.Buffer{}
	e := testEnv(t, cli, out)
	path := filepath.Join(e.ClaudeDir, "settings.json")
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := Install(ctx, e); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	got := string(data)
	for _, want := range []string{`"other-tool session"`, `"other-tool stop"`, `"Bash(ls:*)"`, `"mcp__rexmux__*"`, `'/opt/bin/rexmux' claude session-start`} {
		if !strings.Contains(got, want) {
			t.Fatalf("settings missing %s:\n%s", want, got)
		}
	}
	if strings.Index(got, `"model"`) > strings.Index(got, `"hooks"`) {
		t.Fatal("key order changed")
	}
	if cli.claude["rexmux"] != "/opt/bin/rexmux" || cli.codex["rexmux"] != "/opt/bin/rexmux" {
		t.Fatalf("MCP not registered: %+v %+v", cli.claude, cli.codex)
	}
	codex := cli.codexTOML()
	if !strings.Contains(codex, `env_vars = ["REX_BLOCK"`) || strings.Count(codex, `approval_mode = "approve"`) != 5 {
		t.Fatalf("codex config not patched:\n%s", codex)
	}
	if m, ok := codexGet(ctx, e); !ok || codexWired(e, m) != nil {
		t.Fatalf("codex not wired: %v", codexWired(e, m))
	}
	backups, _ := filepath.Glob(path + ".rexmux-backup-*")
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o644 {
		t.Fatalf("mode changed to %v", info.Mode())
	}

	// Second run: nothing changes.
	before := cli.mutations()
	out.Reset()
	if err := Install(ctx, e); err != nil {
		t.Fatal(err)
	}
	if cli.mutations() != before || strings.Contains(out.String(), "added") {
		t.Fatalf("second install changed something:\n%s", out)
	}
	if cli.codexTOML() != codex {
		t.Fatal("second install rewrote codex config")
	}
	if again, _ := os.ReadFile(path); string(again) != got {
		t.Fatal("second install rewrote settings")
	}

	if err := Remove(ctx, e); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != existing {
		t.Fatalf("remove did not restore the original:\n%s", data)
	}
	if len(cli.claude)+len(cli.codex) != 0 {
		t.Fatal("MCP still registered")
	}
	if cli.codexTOML() != "model = \"x\"\n" {
		t.Fatalf("codex config after remove:\n%s", cli.codexTOML())
	}
}

func TestRemoveWithoutRexmuxIsNoop(t *testing.T) {
	cli, out := newCLIs(), &bytes.Buffer{}
	e := testEnv(t, cli, out)
	path := filepath.Join(e.ClaudeDir, "settings.json")
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Remove(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if cli.mutations() != 0 || strings.Contains(out.String(), "removed") {
		t.Fatalf("remove changed something:\n%s", out)
	}
	if data, _ := os.ReadFile(path); string(data) != existing {
		t.Fatal("settings rewritten")
	}
	if backups, _ := filepath.Glob(path + ".rexmux-backup-*"); len(backups) != 0 {
		t.Fatal("backup made for a no-op")
	}

	// Without any settings file, too.
	e2 := testEnv(t, newCLIs(), &bytes.Buffer{})
	if err := Remove(context.Background(), e2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e2.ClaudeDir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("remove created settings.json")
	}
}

func TestInstallReplacesHookForOldBinary(t *testing.T) {
	cli, out := newCLIs(), &bytes.Buffer{}
	e := testEnv(t, cli, out)
	e.Exe = "/old/rexmux"
	if err := Install(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	e.Exe = "/new/rexmux"
	if err := Install(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(e.ClaudeDir, "settings.json"))
	if strings.Contains(string(data), "/old/rexmux") || strings.Count(string(data), "session-start") != 1 {
		t.Fatalf("settings:\n%s", data)
	}
	if ok, _, _ := ClaudeHookInstalled(e.ClaudeDir, "/new/rexmux"); !ok {
		t.Fatal("hook not found")
	}
	if cli.claude["rexmux"] != "/new/rexmux" {
		t.Fatal("MCP not updated")
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	cli, out := newCLIs(), &bytes.Buffer{}
	e := testEnv(t, cli, out)
	e.DryRun = true
	if err := Install(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if cli.mutations() != 0 {
		t.Fatal("dry run registered MCP")
	}
	if _, err := os.Stat(filepath.Join(e.ClaudeDir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("dry run wrote settings")
	}
	if !strings.Contains(out.String(), "would be added") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestParseVersion(t *testing.T) {
	v, err := parseVersion("2.1.352 (Claude Code)\n")
	if err != nil || v != [3]int{2, 1, 352} || less(v, MinClaude) {
		t.Fatalf("v = %v, %v", v, err)
	}
	if v, _ := parseVersion("2.1.99 (Claude Code)"); !less(v, MinClaude) {
		t.Fatal("2.1.99 not older than minimum")
	}
}
