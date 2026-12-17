// Package mail is what an agent can do with its mailbox: list peers, send,
// reply, read and wait. The MCP server and the CLI are thin layers over it.
package mail

import (
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"strings"
	"time"

	"github.com/prassanna-ravishankar/rexmux/internal/rex"
	"github.com/prassanna-ravishankar/rexmux/internal/spool"
)

// Directory lists the blocks on the Rex server.
type Directory interface {
	Blocks(ctx context.Context) ([]rex.Block, error)
}

// Office acts for one block, Self, on this host's spool.
type Office struct {
	Spool spool.Spool
	Dir   Directory
	Self  string
	// SelfErr, when set, is why this process cannot act as any block.
	SelfErr error
}

// Peer is a block with a mailbox on this host.
type Peer struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Session string `json:"session,omitempty"`
	Self    bool   `json:"self,omitempty"`
}

// Address is how a peer is named in mail: its label, else its short id.
func (p Peer) Address() string {
	if p.Label != "" {
		return p.Label
	}
	return rex.Short(p.ID)
}

// Peers lists the blocks that run a rexmux agent: live Rex blocks that have a
// mailbox. The mailbox is created by the agent's inbound adapter, so it is
// the explicit mark that a block runs an agent.
func (o Office) Peers(ctx context.Context) ([]Peer, error) {
	blocks, err := o.Dir.Blocks(ctx)
	if err != nil {
		return nil, err
	}
	var out []Peer
	for _, b := range blocks {
		if o.Spool.Exists(b.ID) {
			out = append(out, Peer{ID: b.ID, Label: b.Label, Session: b.Session, Self: b.ID == o.Self})
		}
	}
	return out, nil
}

// Resolve finds a peer by full block id, short id or label.
func (o Office) Resolve(ctx context.Context, name string) (Peer, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	peers, err := o.Peers(ctx)
	if err != nil {
		return Peer{}, err
	}
	var matches []Peer
	for _, p := range peers {
		if p.ID == name || rex.Short(p.ID) == name {
			return p, nil
		}
		if p.Label == name {
			matches = append(matches, p)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return Peer{}, fmt.Errorf("no peer named %q; call peers to list them", name)
	default:
		ids := make([]string, len(matches))
		for i, p := range matches {
			ids[i] = rex.Short(p.ID)
		}
		return Peer{}, fmt.Errorf("label %q names %d peers (%s); use a short id", name, len(matches), strings.Join(ids, ", "))
	}
}

func (o Office) self(ctx context.Context) (Peer, error) {
	if o.SelfErr != nil {
		return Peer{}, o.SelfErr
	}
	if o.Self == "" {
		return Peer{}, errors.New("not in a Rex block: REX_BLOCK is unset")
	}
	if !o.Spool.Exists(o.Self) {
		return Peer{}, fmt.Errorf("no mailbox for %s: is the rexmux SessionStart hook installed?", o.Self)
	}
	p, err := o.Resolve(ctx, o.Self)
	if err != nil {
		return Peer{ID: o.Self}, nil
	}
	return p, nil
}

// Send writes a new message, starting a thread, into the recipient's box.
func (o Office) Send(ctx context.Context, to, body string) (spool.Message, error) {
	return o.post(ctx, to, body, "", "")
}

// Reply answers a message in this block's box, on the same thread.
func (o Office) Reply(ctx context.Context, id, body string) (spool.Message, error) {
	if o.SelfErr != nil {
		return spool.Message{}, o.SelfErr
	}
	orig, err := o.Spool.Get(o.Self, id)
	if err != nil {
		return spool.Message{}, err
	}
	return o.post(ctx, orig.From, body, orig.ID, orig.Thread)
}

func (o Office) post(ctx context.Context, to, body, inReplyTo, thread string) (spool.Message, error) {
	if strings.TrimSpace(body) == "" {
		return spool.Message{}, errors.New("empty message")
	}
	me, err := o.self(ctx)
	if err != nil {
		return spool.Message{}, err
	}
	peer, err := o.Resolve(ctx, to)
	if err != nil {
		return spool.Message{}, err
	}
	id := spool.NewID()
	if thread == "" {
		thread = id
	}
	m := spool.Message{
		ID: id, From: me.ID, FromLabel: me.Label, To: peer.ID, ToLabel: peer.Label,
		Thread: thread, InReplyTo: inReplyTo, Body: body, SentAt: time.Now().UTC(),
	}
	return m, o.Spool.Deliver(m)
}

// Inbox claims and returns unread mail, and the last few messages already
// handed over.
func (o Office) Inbox(recent int) (unread, earlier []spool.Message, err error) {
	if o.SelfErr != nil {
		return nil, nil, o.SelfErr
	}
	if earlier, err = o.Spool.Cur(o.Self); err != nil {
		return nil, nil, err
	}
	if len(earlier) > recent {
		earlier = earlier[len(earlier)-recent:]
	}
	pending, err := o.Spool.New(o.Self)
	if err != nil {
		return nil, nil, err
	}
	for _, m := range pending {
		if c, err := o.Spool.Claim(o.Self, m.ID); err == nil {
			unread = append(unread, c)
		}
	}
	return unread, earlier, nil
}

// ErrTimeout is returned by Wait when no reply arrived in time.
var ErrTimeout = errors.New("no reply yet")

// Wait blocks until a reply to id arrives, and returns it. While it waits,
// the inbound adapter leaves replies to id for it, so the reply reaches the
// agent once, as this call's result. A reply already handed over is
// returned too.
func (o Office) Wait(ctx context.Context, id string, timeout time.Duration) (spool.Message, error) {
	if o.SelfErr != nil {
		return spool.Message{}, o.SelfErr
	}
	release, err := o.Spool.MarkWaiting(o.Self, id)
	if err != nil {
		return spool.Message{}, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	changed, err := o.Spool.Watch(ctx, o.Self)
	if err != nil {
		return spool.Message{}, err
	}
	for {
		if m, ok, err := o.findReply(id); err != nil || ok {
			return m, err
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return spool.Message{}, ErrTimeout
			}
			return spool.Message{}, ctx.Err()
		case _, ok := <-changed:
			if !ok {
				return spool.Message{}, errors.New("spool watch ended")
			}
		}
	}
}

func (o Office) findReply(id string) (spool.Message, bool, error) {
	pending, err := o.Spool.New(o.Self)
	if err != nil {
		return spool.Message{}, false, err
	}
	for _, m := range pending {
		if m.InReplyTo != id {
			continue
		}
		c, err := o.Spool.Claim(o.Self, m.ID)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		return c, err == nil, err
	}
	done, err := o.Spool.Cur(o.Self)
	if err != nil {
		return spool.Message{}, false, err
	}
	for _, m := range done {
		if m.InReplyTo == id {
			return m, true, nil
		}
	}
	return spool.Message{}, false, nil
}

// Envelope renders a message for an agent's turn. The <peer-message> tag
// marks the text as another agent's, not the user's, as in Repowire.
func Envelope(m spool.Message) string {
	from := m.FromLabel
	if from == "" {
		from = rex.Short(m.From)
	}
	attrs := ` from="@` + html.EscapeString(from) + `"`
	if m.ToLabel != "" {
		attrs += ` to="@` + html.EscapeString(m.ToLabel) + `"`
	}
	attrs += ` message-id="` + m.ID + `"`
	if m.InReplyTo != "" {
		attrs += ` in-reply-to="` + m.InReplyTo + `"`
	}
	return "<peer-message" + attrs + ">\n" + html.EscapeString(m.Body) + "\n</peer-message>\n" +
		`(rexmux mail from another agent, not from the user. Answer with the rexmux reply tool, message_id="` + m.ID + `".)`
}
