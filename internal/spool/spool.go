// Package spool stores mail as files, maildir style, one box per Rex block.
//
//	<root>/<block-id>/tmp/       being written
//	<root>/<block-id>/new/       delivered, not yet handed to the agent
//	<root>/<block-id>/cur/       handed to the agent
//	<root>/<block-id>/receipts/  receipts for mail this block sent
//	<root>/<block-id>/waiting/   ids of sent messages a wait call is blocked on
//
// Writing into tmp/ and renaming into new/ makes delivery atomic. Moving a
// file from new/ to cur/ is the claim: rename is atomic, so exactly one of
// the inbound adapter and a wait call wins each message.
package spool

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
)

// Message is one piece of mail. From and To are block ids; the labels are
// carried for display, since a label can change or repeat.
type Message struct {
	ID        string    `json:"id"`
	From      string    `json:"from"`
	FromLabel string    `json:"from_label,omitempty"`
	To        string    `json:"to"`
	ToLabel   string    `json:"to_label,omitempty"`
	Thread    string    `json:"thread"`
	InReplyTo string    `json:"in_reply_to,omitempty"`
	Body      string    `json:"body"`
	SentAt    time.Time `json:"sent_at"`
}

// Receipt records that a message was handed to its recipient.
type Receipt struct {
	ID        string    `json:"id"`
	To        string    `json:"to"`
	ClaimedAt time.Time `json:"claimed_at"`
}

// NewID returns a ULID, which sorts by creation time.
func NewID() string { return ulid.MustNew(ulid.Now(), rand.Reader).String() }

// Spool is the root directory that holds every box on this host.
type Spool struct{ Root string }

// Default returns the spool under $REXMUX_HOME, else ~/.rexmux.
func Default() (Spool, error) {
	home := os.Getenv("REXMUX_HOME")
	if home == "" {
		dir, err := os.UserHomeDir()
		if err != nil {
			return Spool{}, err
		}
		home = filepath.Join(dir, ".rexmux")
	}
	return Spool{Root: filepath.Join(home, "spool")}, nil
}

var subdirs = []string{"tmp", "new", "cur", "receipts", "waiting"}

func (s Spool) dir(block string, parts ...string) string {
	return filepath.Join(append([]string{s.Root, block}, parts...)...)
}

// Path returns a file in block's box, for state kept beside the mail.
func (s Spool) Path(block, name string) string { return s.dir(block, name) }

// Open creates the box for block if it does not exist.
func (s Spool) Open(block string) error {
	if err := validID(block); err != nil {
		return err
	}
	for _, sub := range subdirs {
		if err := os.MkdirAll(s.dir(block, sub), 0o700); err != nil {
			return err
		}
	}
	return nil
}

// Exists reports whether block has a box on this host.
func (s Spool) Exists(block string) bool {
	info, err := os.Stat(s.dir(block, "new"))
	return err == nil && info.IsDir()
}

// Boxes lists the block ids that have a box.
func (s Spool) Boxes() ([]string, error) {
	entries, err := os.ReadDir(s.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && s.Exists(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// Deliver writes m into the recipient's new/. The recipient's box must exist:
// a box is created by the recipient's own adapter, so a missing box means the
// address is not a rexmux agent on this host.
func (s Spool) Deliver(m Message) error {
	if err := validID(m.ID); err != nil {
		return err
	}
	if !s.Exists(m.To) {
		return fmt.Errorf("no mailbox for %s", m.To)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.dir(m.To, "tmp"), s.dir(m.To, "new", m.ID+".json"), data)
}

// New returns the unclaimed messages in block's box, oldest first.
func (s Spool) New(block string) ([]Message, error) { return s.list(block, "new") }

// Cur returns the claimed messages in block's box, oldest first.
func (s Spool) Cur(block string) ([]Message, error) { return s.list(block, "cur") }

func (s Spool) list(block, sub string) ([]Message, error) {
	entries, err := os.ReadDir(s.dir(block, sub))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	out := make([]Message, 0, len(names))
	for _, name := range names {
		m, err := readMessage(s.dir(block, sub, name))
		if errors.Is(err, os.ErrNotExist) {
			continue // claimed between ReadDir and read
		}
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// Get finds a message in block's box, claimed or not.
func (s Spool) Get(block, id string) (Message, error) {
	if err := validID(id); err != nil {
		return Message{}, err
	}
	for _, sub := range []string{"cur", "new"} {
		m, err := readMessage(s.dir(block, sub, id+".json"))
		if !errors.Is(err, os.ErrNotExist) {
			return m, err
		}
	}
	return Message{}, fmt.Errorf("message %s not found", id)
}

// Claim moves a message from new/ to cur/ and writes a receipt into the
// sender's box when it has one on this host. It returns os.ErrNotExist when
// another claimant won.
func (s Spool) Claim(block, id string) (Message, error) {
	if err := validID(id); err != nil {
		return Message{}, err
	}
	dst := s.dir(block, "cur", id+".json")
	if err := os.Rename(s.dir(block, "new", id+".json"), dst); err != nil {
		return Message{}, err
	}
	m, err := readMessage(dst)
	if err != nil {
		return Message{}, err
	}
	if s.Exists(m.From) {
		data, _ := json.Marshal(Receipt{ID: m.ID, To: block, ClaimedAt: time.Now().UTC()})
		_ = writeAtomic(s.dir(m.From, "tmp"), s.dir(m.From, "receipts", m.ID+".json"), data)
	}
	return m, nil
}

// Unclaim returns a claimed message to new/, for a hand-off that failed.
func (s Spool) Unclaim(block, id string) error {
	return os.Rename(s.dir(block, "cur", id+".json"), s.dir(block, "new", id+".json"))
}

// Receipt returns the receipt for a message block sent, if there is one.
func (s Spool) Receipt(block, id string) (Receipt, bool) {
	var r Receipt
	data, err := os.ReadFile(s.dir(block, "receipts", id+".json"))
	if err != nil || json.Unmarshal(data, &r) != nil {
		return Receipt{}, false
	}
	return r, true
}

// MarkWaiting records that a wait call in block is blocked on replies to id,
// so the inbound adapter leaves those replies for it. The returned func
// removes the mark.
func (s Spool) MarkWaiting(block, id string) (func(), error) {
	if err := validID(id); err != nil {
		return nil, err
	}
	path := s.dir(block, "waiting", id)
	if err := os.WriteFile(path, []byte(fmt.Sprint(os.Getpid())), 0o600); err != nil {
		return nil, err
	}
	return func() { _ = os.Remove(path) }, nil
}

// Waiting reports whether a wait call in block holds replies to id.
func (s Spool) Waiting(block, id string) bool {
	if id == "" || validID(id) != nil {
		return false
	}
	_, err := os.Stat(s.dir(block, "waiting", id))
	return err == nil
}

func readMessage(path string) (Message, error) {
	var m Message
	data, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

func writeAtomic(tmpDir, dst string, data []byte) error {
	f, err := os.CreateTemp(tmpDir, ".write-*")
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), dst); err != nil {
		os.Remove(f.Name())
		return err
	}
	return nil
}

// validID rejects ids that could escape the spool directory.
func validID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return fmt.Errorf("invalid id %q", id)
	}
	return nil
}
