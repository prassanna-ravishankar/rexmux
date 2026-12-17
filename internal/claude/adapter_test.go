package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prassanna-ravishankar/rexmux/internal/spool"
)

// fakeInbox listens like Claude's session inbox and reports each user frame.
func fakeInbox(t *testing.T, token string) (Inbox, <-chan string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "rx") // short: unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan string, 16)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				sc := bufio.NewScanner(conn)
				authed := token == ""
				for sc.Scan() {
					var f struct {
						Type    string `json:"type"`
						Token   string `json:"token"`
						Message struct {
							Content string `json:"content"`
						} `json:"message"`
					}
					if json.Unmarshal(sc.Bytes(), &f) != nil {
						return
					}
					switch {
					case f.Type == "auth":
						authed = f.Token == token
					case f.Type == "user" && authed:
						got <- f.Message.Content
					}
				}
			}()
		}
	}()
	return Inbox{Socket: path, Token: token}, got
}

func TestAdapterDeliversAndSkipsWaitedReplies(t *testing.T) {
	s := spool.Spool{Root: t.TempDir()}
	for _, b := range []string{"block:a", "block:b"} {
		if err := s.Open(b); err != nil {
			t.Fatal(err)
		}
	}
	inbox, got := fakeInbox(t, "secret")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := Adapter{Spool: s, Block: "block:b", Inbox: inbox, Log: log.New(io.Discard, "", 0)}
	go func() { _ = a.Run(ctx) }()

	held := spool.NewID()
	release, err := s.MarkWaiting("block:b", held)
	if err != nil {
		t.Fatal(err)
	}
	deliver := func(body, inReplyTo string) spool.Message {
		id := spool.NewID()
		m := spool.Message{ID: id, From: "block:a", FromLabel: "alpha", To: "block:b", Thread: id, InReplyTo: inReplyTo, Body: body, SentAt: time.Now()}
		if err := s.Deliver(m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	waited := deliver("for the wait call", held)
	plain := deliver("hello beta", "")

	select {
	case text := <-got:
		if !strings.Contains(text, "hello beta") || !strings.Contains(text, `from="@alpha"`) {
			t.Fatalf("delivered %q", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing delivered")
	}
	if _, ok := s.Receipt("block:a", plain.ID); !ok {
		t.Fatal("no receipt for delivered message")
	}
	if pending, _ := s.New("block:b"); len(pending) != 1 || pending[0].ID != waited.ID {
		t.Fatalf("waited reply not left in new/: %+v", pending)
	}

	release() // the wait call gave up: the adapter now delivers the reply
	select {
	case text := <-got:
		if !strings.Contains(text, "for the wait call") {
			t.Fatalf("delivered %q", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("released reply not delivered")
	}
}
