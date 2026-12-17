// Package claude is the Claude Code inbound adapter. Claude Code (2.1.224+)
// gives its hooks an authenticated per-session inbox socket; a message
// written there starts a turn on an idle session and queues on a busy one.
// rexmux never types into panes.
package claude

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"time"
)

// The variables Claude Code sets for its hooks.
const (
	SocketEnv = "CLAUDE_CODE_MESSAGING_SOCKET"
	TokenEnv  = "CLAUDE_CODE_MESSAGING_TOKEN"
)

// Inbox is one Claude session's native inbox.
type Inbox struct {
	Socket string
	Token  string
}

// InboxFromEnv returns the inbox Claude Code named in the environment.
func InboxFromEnv() (Inbox, error) {
	socket := strings.TrimPrefix(os.Getenv(SocketEnv), "uds:")
	if socket == "" {
		return Inbox{}, errors.New(SocketEnv + " is unset; Claude Code 2.1.224 or newer is required")
	}
	return Inbox{Socket: socket, Token: os.Getenv(TokenEnv)}, nil
}

// Deliver writes text into the session as a user turn. Success means Claude
// accepted the frame; its own crossSessionInbound settings may still hold it.
func (in Inbox) Deliver(text string) error {
	conn, err := net.DialTimeout("unix", in.Socket, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	enc := json.NewEncoder(conn)
	if in.Token != "" {
		if err := enc.Encode(map[string]any{"type": "auth", "token": in.Token}); err != nil {
			return err
		}
	}
	return enc.Encode(map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": text},
	})
}
