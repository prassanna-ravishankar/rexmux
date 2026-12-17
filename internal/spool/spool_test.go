package spool

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

func newSpool(t *testing.T, blocks ...string) Spool {
	t.Helper()
	s := Spool{Root: t.TempDir()}
	for _, b := range blocks {
		if err := s.Open(b); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func msg(from, to, body string) Message {
	id := NewID()
	return Message{ID: id, From: from, To: to, Thread: id, Body: body, SentAt: time.Now().UTC()}
}

func TestDeliverListClaim(t *testing.T) {
	s := newSpool(t, "block:a", "block:b")
	m := msg("block:a", "block:b", "hello")
	if err := s.Deliver(m); err != nil {
		t.Fatal(err)
	}
	got, err := s.New("block:b")
	if err != nil || len(got) != 1 || got[0].Body != "hello" {
		t.Fatalf("New = %v, %v", got, err)
	}
	if _, err := s.Claim("block:b", m.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.New("block:b"); len(got) != 0 {
		t.Fatalf("new/ not empty after claim: %v", got)
	}
	if got, _ := s.Cur("block:b"); len(got) != 1 {
		t.Fatalf("cur/ = %v", got)
	}
	if r, ok := s.Receipt("block:a", m.ID); !ok || r.To != "block:b" {
		t.Fatalf("receipt = %v, %v", r, ok)
	}
	if _, err := s.Claim("block:b", m.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("second claim err = %v", err)
	}
}

func TestDeliverNeedsBox(t *testing.T) {
	s := newSpool(t, "block:a")
	if err := s.Deliver(msg("block:a", "block:missing", "x")); err == nil {
		t.Fatal("delivered to a block without a box")
	}
}

func TestOrderAndUnclaim(t *testing.T) {
	s := newSpool(t, "block:a", "block:b")
	var ids []string
	for _, body := range []string{"1", "2", "3"} {
		m := msg("block:a", "block:b", body)
		ids = append(ids, m.ID)
		if err := s.Deliver(m); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	got, _ := s.New("block:b")
	for i, m := range got {
		if m.ID != ids[i] {
			t.Fatalf("order: got %s at %d, want %s", m.ID, i, ids[i])
		}
	}
	if _, err := s.Claim("block:b", ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.Unclaim("block:b", ids[0]); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.New("block:b"); len(got) != 3 {
		t.Fatalf("after unclaim new/ has %d", len(got))
	}
}

func TestClaimRaceHasOneWinner(t *testing.T) {
	s := newSpool(t, "block:a", "block:b")
	m := msg("block:a", "block:b", "x")
	if err := s.Deliver(m); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wins := make(chan struct{}, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Claim("block:b", m.ID); err == nil {
				wins <- struct{}{}
			}
		}()
	}
	wg.Wait()
	close(wins)
	if n := len(wins); n != 1 {
		t.Fatalf("%d winners", n)
	}
}

func TestWaitingMark(t *testing.T) {
	s := newSpool(t, "block:a")
	release, err := s.MarkWaiting("block:a", "01ABC")
	if err != nil {
		t.Fatal(err)
	}
	if !s.Waiting("block:a", "01ABC") {
		t.Fatal("mark not seen")
	}
	release()
	if s.Waiting("block:a", "01ABC") {
		t.Fatal("mark not released")
	}
}

func TestRejectsPathIDs(t *testing.T) {
	s := newSpool(t)
	for _, id := range []string{"", "..", "a/b"} {
		if err := s.Open(id); err == nil {
			t.Fatalf("Open(%q) accepted", id)
		}
	}
}

func TestWatchSignalsOnDelivery(t *testing.T) {
	s := newSpool(t, "block:a", "block:b")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := s.Watch(ctx, "block:b")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Deliver(msg("block:a", "block:b", "x")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("no signal")
	}
}
