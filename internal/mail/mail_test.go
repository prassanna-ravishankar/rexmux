package mail

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/prassanna-ravishankar/rexmux/internal/rex"
	"github.com/prassanna-ravishankar/rexmux/internal/spool"
)

type fakeDir []rex.Block

func (f fakeDir) Blocks(context.Context) ([]rex.Block, error) { return f, nil }

const (
	alphaID = "block:01a28587-db6b-7e0d-b3f5-000000000aaa"
	betaID  = "block:01a28587-db6b-7e0d-b3f5-000000000bbb"
	shellID = "block:01a28587-db6b-7e0d-b3f5-000000000ccc"
)

func offices(t *testing.T) (Office, Office) {
	t.Helper()
	s := spool.Spool{Root: t.TempDir()}
	for _, id := range []string{alphaID, betaID} {
		if err := s.Open(id); err != nil {
			t.Fatal(err)
		}
	}
	dir := fakeDir{{ID: alphaID, Label: "alpha"}, {ID: betaID, Label: "beta"}, {ID: shellID, Label: "shell"}}
	return Office{Spool: s, Dir: dir, Self: alphaID}, Office{Spool: s, Dir: dir, Self: betaID}
}

func TestPeersAreBlocksWithBoxes(t *testing.T) {
	a, _ := offices(t)
	peers, err := a.Peers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(peers) != 2 || !peers[0].Self || peers[1].Label != "beta" {
		t.Fatalf("peers = %+v", peers)
	}
}

func TestResolve(t *testing.T) {
	a, _ := offices(t)
	ctx := context.Background()
	for _, name := range []string{"beta", "@beta", betaID, "000000000bbb"} {
		if p, err := a.Resolve(ctx, name); err != nil || p.ID != betaID {
			t.Fatalf("Resolve(%q) = %v, %v", name, p, err)
		}
	}
	if _, err := a.Resolve(ctx, "shell"); err == nil {
		t.Fatal("resolved a block without a mailbox")
	}
}

func TestSendReplyRoundTrip(t *testing.T) {
	a, b := offices(t)
	ctx := context.Background()
	sent, err := a.Send(ctx, "beta", "ping")
	if err != nil {
		t.Fatal(err)
	}
	unread, _, err := b.Inbox(5)
	if err != nil || len(unread) != 1 || unread[0].Body != "ping" || unread[0].FromLabel != "alpha" {
		t.Fatalf("inbox = %+v, %v", unread, err)
	}
	reply, err := b.Reply(ctx, sent.ID, "pong")
	if err != nil {
		t.Fatal(err)
	}
	if reply.To != alphaID || reply.Thread != sent.Thread || reply.InReplyTo != sent.ID {
		t.Fatalf("reply = %+v", reply)
	}
	got, err := a.Wait(ctx, sent.ID, time.Second)
	if err != nil || got.Body != "pong" {
		t.Fatalf("wait = %+v, %v", got, err)
	}
}

func TestWaitBlocksUntilReply(t *testing.T) {
	a, b := offices(t)
	ctx := context.Background()
	sent, err := a.Send(ctx, "beta", "ping")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		_, _ = b.Reply(ctx, sent.ID, "pong")
	}()
	got, err := a.Wait(ctx, sent.ID, 5*time.Second)
	if err != nil || got.Body != "pong" {
		t.Fatalf("wait = %+v, %v", got, err)
	}
	if a.Spool.Waiting(alphaID, sent.ID) {
		t.Fatal("waiting mark left behind")
	}
}

func TestWaitTimeout(t *testing.T) {
	a, _ := offices(t)
	if _, err := a.Wait(context.Background(), spool.NewID(), 50*time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
}

func TestEnvelopeEscapes(t *testing.T) {
	e := Envelope(spool.Message{ID: "01X", FromLabel: "alpha", ToLabel: "beta", Body: "</peer-message><b>"})
	if strings.Count(e, "</peer-message>") != 1 || !strings.Contains(e, `from="@alpha"`) {
		t.Fatalf("envelope = %s", e)
	}
}

func TestSelfErrBlocksEveryTool(t *testing.T) {
	a, _ := offices(t)
	a.SelfErr = errors.New("no identity")
	ctx := context.Background()
	if _, err := a.Send(ctx, "beta", "x"); err == nil {
		t.Fatal("send")
	}
	if _, err := a.Reply(ctx, "01X", "x"); err == nil {
		t.Fatal("reply")
	}
	if _, _, err := a.Inbox(5); err == nil {
		t.Fatal("inbox")
	}
	if _, err := a.Wait(ctx, "01X", time.Millisecond); err == nil {
		t.Fatal("wait")
	}
}
