// Package rex reads blocks from the Rex server through the rex CLI.
package rex

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Block is a Rex block, which rexmux treats as an agent's address.
type Block struct {
	ID      string `json:"block_id"`
	Label   string `json:"label"`
	Session string `json:"session"`
}

// Short returns the last segment of a block id, which is unique in practice
// and readable in a peer list.
func Short(id string) string {
	id = strings.TrimPrefix(id, "block:")
	if i := strings.LastIndex(id, "-"); i >= 0 {
		return id[i+1:]
	}
	return id
}

// Binary returns the rex CLI to run: $REXMUX_REX, else rex in $REX_BIN_DIR,
// which Rex sets in every block, else rex on PATH.
func Binary() string {
	if p := os.Getenv("REXMUX_REX"); p != "" {
		return p
	}
	if dir := os.Getenv("REX_BIN_DIR"); dir != "" {
		if p := filepath.Join(dir, "rex"); isFile(p) {
			return p
		}
	}
	return "rex"
}

// CLI runs the rex CLI against the server the environment names. It never
// starts a server.
type CLI struct{ Path string }

func (c CLI) run(ctx context.Context, out any, args ...string) error {
	path := c.Path
	if path == "" {
		path = Binary()
	}
	cmd := exec.CommandContext(ctx, path, append([]string{"--autostart=false"}, args...)...)
	data, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return fmt.Errorf("rex %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
		}
		return fmt.Errorf("rex %s: %w", strings.Join(args, " "), err)
	}
	return json.Unmarshal(data, out)
}

// Blocks lists every block in every session on the server.
func (c CLI) Blocks(ctx context.Context) ([]Block, error) {
	var sessions struct {
		Sessions []struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		} `json:"sessions"`
	}
	if err := c.run(ctx, &sessions, "ls", "--json"); err != nil {
		return nil, err
	}
	var out []Block
	for _, s := range sessions.Sessions {
		var blocks struct {
			Blocks []Block `json:"blocks"`
		}
		if err := c.run(ctx, &blocks, "block", "ls", "-s", s.ID, "--json"); err != nil {
			return nil, err
		}
		for _, b := range blocks.Blocks {
			b.Session = s.Label
			out = append(out, b)
		}
	}
	return out, nil
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
