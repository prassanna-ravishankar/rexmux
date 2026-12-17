// Package mcpserver is `rexmux mcp`: a stdio MCP server with the five mail
// tools. It is outbound only; inbound mail reaches the agent through its
// runtime adapter.
package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/prassanna-ravishankar/rexmux/internal/mail"
	"github.com/prassanna-ravishankar/rexmux/internal/rex"
	"github.com/prassanna-ravishankar/rexmux/internal/spool"
)

type empty struct{}

type sendIn struct {
	To   string `json:"to" jsonschema:"the peer's label, short id or full block id"`
	Body string `json:"body" jsonschema:"the message"`
}

type replyIn struct {
	MessageID string `json:"message_id" jsonschema:"the message-id of the message being answered"`
	Body      string `json:"body" jsonschema:"the reply"`
}

type inboxIn struct {
	Recent int `json:"recent,omitempty" jsonschema:"how many already-delivered messages to include (default 5)"`
}

type waitIn struct {
	MessageID      string `json:"message_id" jsonschema:"the message-id returned by send"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"how long to wait (default 300, at most 1800)"`
}

// New returns the server for one agent's office.
func New(office mail.Office, version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "rexmux", Version: version}, nil)

	mcp.AddTool(s, &mcp.Tool{Name: "peers", Description: "List the agents you can mail: Rex blocks on this host that run rexmux."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, any, error) {
			peers, err := office.Peers(ctx)
			if err != nil {
				return nil, nil, err
			}
			var b strings.Builder
			for _, p := range peers {
				self := ""
				if p.Self {
					self = " (you)"
				}
				fmt.Fprintf(&b, "@%s  id=%s  session=%s%s\n", p.Address(), rex.Short(p.ID), p.Session, self)
			}
			if b.Len() == 0 {
				b.WriteString("no peers\n")
			}
			return text(b.String()), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "send", Description: "Send a message to another agent. It starts a new thread and returns its message_id; pass that to wait to block for the answer."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in sendIn) (*mcp.CallToolResult, any, error) {
			m, err := office.Send(ctx, in.To, in.Body)
			if err != nil {
				return nil, nil, err
			}
			return sent(m), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "reply", Description: "Answer a message you received, on its thread."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in replyIn) (*mcp.CallToolResult, any, error) {
			m, err := office.Reply(ctx, in.MessageID, in.Body)
			if err != nil {
				return nil, nil, err
			}
			return sent(m), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "inbox", Description: "Read mail that has not been delivered into your turn yet, and the last few delivered messages."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in inboxIn) (*mcp.CallToolResult, any, error) {
			recent := in.Recent
			if recent <= 0 {
				recent = 5
			}
			unread, earlier, err := office.Inbox(recent)
			if err != nil {
				return nil, nil, err
			}
			var b strings.Builder
			fmt.Fprintf(&b, "unread: %d\n", len(unread))
			for _, m := range unread {
				b.WriteString(mail.Envelope(m) + "\n")
			}
			if len(earlier) > 0 {
				fmt.Fprintf(&b, "\nearlier (already delivered): %d\n", len(earlier))
				for _, m := range earlier {
					fmt.Fprintf(&b, "%s @%s: %s\n", m.ID, labelOf(m.FromLabel, m.From), oneLine(m.Body))
				}
			}
			return text(b.String()), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "wait", Description: "Block until a reply to a message you sent arrives, and return it. The reply then comes only through this call."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in waitIn) (*mcp.CallToolResult, any, error) {
			timeout := time.Duration(in.TimeoutSeconds) * time.Second
			if timeout <= 0 {
				timeout = 5 * time.Minute
			}
			timeout = min(timeout, 30*time.Minute)
			m, err := office.Wait(ctx, in.MessageID, timeout)
			if err == mail.ErrTimeout {
				return text(fmt.Sprintf("no reply to %s after %s; it will arrive as a <peer-message> when it comes", in.MessageID, timeout)), nil, nil
			}
			if err != nil {
				return nil, nil, err
			}
			return text(mail.Envelope(m)), nil, nil
		})

	return s
}

func sent(m spool.Message) *mcp.CallToolResult {
	return text(fmt.Sprintf("sent message_id=%s to @%s thread=%s", m.ID, labelOf(m.ToLabel, m.To), m.Thread))
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

func labelOf(label, id string) string {
	if label != "" {
		return label
	}
	return rex.Short(id)
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	return s
}
