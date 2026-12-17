package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/prassanna-ravishankar/rexmux/internal/jsonx"
)

const (
	hookSuffix = " claude session-start"
	allowRule  = "mcp__rexmux__*"
)

// HookCommand is the SessionStart hook command for exe.
func HookCommand(exe string) string { return shellQuote(exe) + hookSuffix }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// isOurHook matches any rexmux SessionStart hook, whatever binary path it
// names, so an upgrade replaces the old one instead of adding a second.
func isOurHook(command string) bool {
	return strings.Contains(command, "rexmux") && strings.HasSuffix(command, hookSuffix)
}

func (e Env) settingsPath() string { return filepath.Join(e.ClaudeDir, "settings.json") }

func claudeInstall(ctx context.Context, e Env) error {
	if err := claudeMCP(ctx, e, true); err != nil {
		return err
	}
	return e.editSettings(func(s *jsonx.Object) ([]string, error) {
		var changed []string
		if c, err := setHook(s, HookCommand(e.Exe)); err != nil {
			return nil, err
		} else if c {
			changed = append(changed, "SessionStart hook")
		}
		if c, err := setAllow(s, true); err != nil {
			return nil, err
		} else if c {
			changed = append(changed, "allow "+allowRule)
		}
		return changed, nil
	}, "added")
}

func claudeRemove(ctx context.Context, e Env) error {
	if err := claudeMCP(ctx, e, false); err != nil {
		return err
	}
	return e.editSettings(func(s *jsonx.Object) ([]string, error) {
		var changed []string
		if c, err := removeHooks(s); err != nil {
			return nil, err
		} else if c {
			changed = append(changed, "SessionStart hook")
		}
		if c, err := setAllow(s, false); err != nil {
			return nil, err
		} else if c {
			changed = append(changed, "allow "+allowRule)
		}
		return changed, nil
	}, "removed")
}

// claudeMCP registers (or removes) the user-scope MCP server through the
// claude CLI, which owns that file's format.
func claudeMCP(ctx context.Context, e Env, want bool) error {
	out, err := e.Run(ctx, "claude", "mcp", "get", "rexmux")
	present := err == nil && strings.Contains(out, "User config")
	current := present && strings.Contains(out, "Command: "+e.Exe) && strings.Contains(out, "Args: mcp")
	what := "MCP server rexmux (user scope)"
	switch {
	case want && current:
		e.report("claude", what, "unchanged")
		return nil
	case !want && !present:
		e.report("claude", what, "unchanged")
		return nil
	}
	if present && !e.DryRun {
		if out, err := e.Run(ctx, "claude", "mcp", "remove", "-s", "user", "rexmux"); err != nil {
			return fmt.Errorf("claude mcp remove: %v: %s", err, strings.TrimSpace(out))
		}
	}
	if want && !e.DryRun {
		if out, err := e.Run(ctx, "claude", "mcp", "add", "-s", "user", "rexmux", "--", e.Exe, "mcp"); err != nil {
			return fmt.Errorf("claude mcp add: %v: %s", err, strings.TrimSpace(out))
		}
	}
	action := "removed"
	if want {
		action = "added"
		if present {
			action = "updated"
		}
	}
	e.report("claude", what, action)
	return nil
}

// editSettings applies edit to Claude's settings.json and writes it back,
// with a backup, only when something changed.
func (e Env) editSettings(edit func(*jsonx.Object) ([]string, error), action string) error {
	path := e.settingsPath()
	old, err := os.ReadFile(path)
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	root := jsonx.NewObject()
	if existed && len(strings.TrimSpace(string(old))) > 0 {
		v, err := jsonx.Parse(old)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		obj, ok := v.(*jsonx.Object)
		if !ok {
			return fmt.Errorf("%s: not a JSON object", path)
		}
		root = obj
	}
	changed, err := edit(root)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(changed) == 0 {
		e.report("claude", "settings.json", "unchanged")
		return nil
	}
	for _, c := range changed {
		e.report("claude", c, action)
	}
	if e.DryRun {
		return nil
	}
	if !existed && root.Len() == 0 {
		return nil
	}
	data, err := jsonx.Marshal(root)
	if err != nil {
		return err
	}
	backup, err := e.writeWithBackup(path, old, data, existed)
	if err != nil {
		return err
	}
	if backup != "" {
		fmt.Fprintf(e.Out, "claude  backup: %s\n", backup)
	}
	return nil
}

// setHook makes command the only rexmux SessionStart hook. Other hooks are
// left as they are.
func setHook(s *jsonx.Object, command string) (bool, error) {
	if found, err := findHook(s, command); err != nil || found {
		return false, err
	}
	if _, err := removeHooks(s); err != nil {
		return false, err
	}
	hooks, err := s.Child("hooks")
	if err != nil {
		return false, err
	}
	groups, _ := hooks.Get("SessionStart")
	list, ok := groups.([]any)
	if groups != nil && !ok {
		return false, errors.New("hooks.SessionStart is not a list")
	}
	entry := jsonx.NewObject()
	entry.Set("type", "command")
	entry.Set("command", command)
	group := jsonx.NewObject()
	group.Set("hooks", []any{entry})
	hooks.Set("SessionStart", append(list, group))
	return true, nil
}

func findHook(s *jsonx.Object, command string) (bool, error) {
	found := false
	err := eachSessionStartHook(s, func(h *jsonx.Object) bool {
		if c, _ := h.Get("command"); c == command {
			found = true
		}
		return false
	})
	return found, err
}

// removeHooks deletes every rexmux SessionStart hook, then any group, list
// or object that held only rexmux hooks.
func removeHooks(s *jsonx.Object) (bool, error) {
	removed := false
	err := eachSessionStartHook(s, func(h *jsonx.Object) bool {
		c, _ := h.Get("command")
		cmd, _ := c.(string)
		if isOurHook(cmd) {
			removed = true
			return true
		}
		return false
	})
	return removed, err
}

// eachSessionStartHook calls fn for each hook under hooks.SessionStart and
// deletes those for which it returns true, pruning containers it empties.
func eachSessionStartHook(s *jsonx.Object, fn func(*jsonx.Object) bool) error {
	hv, ok := s.Get("hooks")
	if !ok {
		return nil
	}
	hooks, ok := hv.(*jsonx.Object)
	if !ok {
		return errors.New("hooks is not an object")
	}
	gv, ok := hooks.Get("SessionStart")
	if !ok {
		return nil
	}
	groups, ok := gv.([]any)
	if !ok {
		return errors.New("hooks.SessionStart is not a list")
	}
	var keptGroups []any
	pruned := false
	for _, g := range groups {
		group, ok := g.(*jsonx.Object)
		if !ok {
			keptGroups = append(keptGroups, g)
			continue
		}
		lv, _ := group.Get("hooks")
		list, ok := lv.([]any)
		if !ok {
			keptGroups = append(keptGroups, g)
			continue
		}
		var kept []any
		for _, h := range list {
			if ho, ok := h.(*jsonx.Object); ok && fn(ho) {
				continue
			}
			kept = append(kept, h)
		}
		if len(kept) == len(list) {
			keptGroups = append(keptGroups, g)
			continue
		}
		pruned = true
		if len(kept) > 0 {
			group.Set("hooks", kept)
			keptGroups = append(keptGroups, group)
		}
	}
	if !pruned {
		return nil
	}
	if len(keptGroups) > 0 {
		hooks.Set("SessionStart", keptGroups)
		return nil
	}
	hooks.Delete("SessionStart")
	if hooks.Len() == 0 {
		s.Delete("hooks")
	}
	return nil
}

// setAllow adds or removes the permission rule for the rexmux tools.
func setAllow(s *jsonx.Object, want bool) (bool, error) {
	_, existed := s.Get("permissions")
	if !existed && !want {
		return false, nil
	}
	perms, err := s.Child("permissions")
	if err != nil {
		return false, err
	}
	av, _ := perms.Get("allow")
	allow, ok := av.([]any)
	if av != nil && !ok {
		return false, errors.New("permissions.allow is not a list")
	}
	idx := -1
	for i, r := range allow {
		if r == allowRule {
			idx = i
		}
	}
	switch {
	case want && idx >= 0, !want && idx < 0:
		return false, nil
	case want:
		perms.Set("allow", append(allow, allowRule))
	default:
		allow = append(allow[:idx], allow[idx+1:]...)
		if len(allow) > 0 {
			perms.Set("allow", allow)
		} else {
			perms.Delete("allow")
			if perms.Len() == 0 {
				s.Delete("permissions")
			}
		}
	}
	return true, nil
}

// ClaudeHookInstalled reports whether settings.json has the hook for exe,
// and the hook it found if it names another binary.
func ClaudeHookInstalled(claudeDir, exe string) (ok bool, other string, err error) {
	data, err := os.ReadFile(filepath.Join(claudeDir, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	v, err := jsonx.Parse(data)
	if err != nil {
		return false, "", err
	}
	s, isObj := v.(*jsonx.Object)
	if !isObj {
		return false, "", errors.New("settings.json is not an object")
	}
	err = eachSessionStartHook(s, func(h *jsonx.Object) bool {
		c, _ := h.Get("command")
		cmd, _ := c.(string)
		switch {
		case cmd == HookCommand(exe):
			ok = true
		case isOurHook(cmd):
			other = cmd
		}
		return false
	})
	return ok, other, err
}
