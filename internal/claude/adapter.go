package claude

import (
	"context"
	"errors"
	"log"
	"os"
	"syscall"
	"time"

	"github.com/prassanna-ravishankar/rexmux/internal/mail"
	"github.com/prassanna-ravishankar/rexmux/internal/spool"
)

// Adapter hands each message that lands in a block's new/ to the Claude
// session running in that block.
type Adapter struct {
	Spool    spool.Spool
	Block    string
	Inbox    Inbox
	AgentPID int
	Log      *log.Logger
}

// livenessEvery is how often the adapter checks that its agent still runs.
// Mail arrival is event driven; only the exit check is periodic.
const livenessEvery = 2 * time.Second

// Run delivers until ctx ends or the agent exits. A failed hand-off is
// retried on the next liveness tick.
func (a Adapter) Run(ctx context.Context) error {
	changed, err := a.Spool.Watch(ctx, a.Block)
	if err != nil {
		return err
	}
	tick := time.NewTicker(livenessEvery)
	defer tick.Stop()
	scan, failed := true, false
	for {
		if scan {
			err := a.deliverPending()
			if err != nil {
				a.Log.Printf("deliver: %v", err)
			}
			scan, failed = false, err != nil
		}
		select {
		case <-ctx.Done():
			return nil
		case _, ok := <-changed:
			if !ok {
				return errors.New("spool watch ended")
			}
			scan = true
		case <-tick.C:
			if a.AgentPID > 0 && !alive(a.AgentPID) {
				a.Log.Printf("agent %d exited", a.AgentPID)
				return nil
			}
			scan = failed
		}
	}
}

// deliverPending hands over every unclaimed message, oldest first, except
// replies that a wait call is blocked on: those go to the wait call.
func (a Adapter) deliverPending() error {
	pending, err := a.Spool.New(a.Block)
	if err != nil {
		return err
	}
	for _, m := range pending {
		if a.Spool.Waiting(a.Block, m.InReplyTo) {
			continue
		}
		claimed, err := a.Spool.Claim(a.Block, m.ID)
		if errors.Is(err, os.ErrNotExist) {
			continue // a wait call or inbox read took it
		}
		if err != nil {
			return err
		}
		if err := a.Inbox.Deliver(mail.Envelope(claimed)); err != nil {
			if uerr := a.Spool.Unclaim(a.Block, m.ID); uerr != nil {
				a.Log.Printf("unclaim %s: %v", m.ID, uerr)
			}
			return err
		}
		a.Log.Printf("delivered %s from %s", m.ID, claimed.From)
	}
	return nil
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
