// Package codex holds what rexmux knows about the Codex runtime.
package codex

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// ErrSharedDaemon explains why rexmux cannot act for an agent whose MCP
// server runs in Codex's shared app-server daemon: one daemon serves every
// Codex session, so the server cannot tell which Rex block is calling.
var ErrSharedDaemon = errors.New("rexmux is running in Codex's shared app-server daemon, so it cannot tell which Rex block is calling; start Codex in Rex with `codex --no-daemon`")

// UnderSharedDaemon reports whether this process was started by Codex's
// managed app-server daemon.
func UnderSharedDaemon() bool {
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(os.Getppid())).Output()
	if err != nil {
		return false
	}
	return IsSharedDaemon(string(out))
}

// IsSharedDaemon reports whether a process command line is Codex's managed
// app-server daemon.
func IsSharedDaemon(command string) bool {
	return strings.Contains(command, "app-server") && strings.Contains(command, "--managed-daemon")
}
