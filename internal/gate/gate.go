// Package gate lets the user decide before something happens that a model wants. It is the
// one place where that is decided, for tools of every kind: a model has no way to answer.
// While a question is open, swoop's own mouse and keyboard do nothing, or it could press
// the button itself.
package gate

import (
	"context"
	"errors"
	"sync"
	"time"

	"swoop/internal/tool"
)

var (
	ErrNo     = errors.New("the user said no to this, so it was not done. Do not try to get the same done another way. Finish with a word on what is left undone, or ask what they want instead")
	ErrNobody = errors.New("this needs the user's approval, and there is nobody to ask, so it was not done")
	ErrLate   = errors.New("the user did not answer, so this was not done. Say what you wanted to do, and finish")
	ErrFrozen = errors.New("not while the user is being asked")
)

// Settle is for how long a new question takes no yes: a click or a line that was already
// on its way was not meant for it.
var Settle = 700 * time.Millisecond

// Patience is how long a question stays open.
var Patience = 5 * time.Minute

// Entry is a decision, for the record.
type Entry struct {
	At       time.Time `json:"at"`
	Title    string    `json:"what"`
	Text     string    `json:"text"`
	Place    string    `json:"where,omitempty"`
	Decision string    `json:"decision"`
}

// Gate asks one question at a time. The zero value refuses everything.
type Gate struct {
	// Show puts a question before the user, and reports whether there is one; nil takes it
	// away. It must not block.
	Show func(*tool.Request) bool
	// Note, if set, keeps what was decided.
	Note func(Entry)

	one   sync.Mutex // held while a question is open
	mu    sync.Mutex // guards the rest
	reply chan bool  // nil while there is no question
	since time.Time
	trust bool // the user wants no questions
}

// Trust turns the questions off, or on again. One that is open is thereby allowed. Only the
// user may do this, as with Answer.
func (g *Gate) Trust(on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.trust = on; on && g.reply != nil {
		select {
		case g.reply <- true:
		default: // answered already
		}
	}
}

func (g *Gate) Trusts() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.trust
}

// Passes reports whether something may be done without asking, and keeps a record of it.
// As nobody has to read it first, it may be of any length.
func (g *Gate) Passes(r tool.Request) bool {
	if !g.Trusts() {
		return false
	}
	g.one.Lock()
	defer g.one.Unlock()
	if g.Note != nil {
		g.Note(Entry{time.Now(), r.Title, r.Text, r.Place, "trusted"})
	}
	return true
}

// Open reports whether the user is being asked something.
func (g *Gate) Open() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reply != nil
}

// Frozen is an error while swoop must keep its hands still.
func (g *Gate) Frozen() error {
	if g.Open() {
		return ErrFrozen
	}
	return nil
}

// Ask returns nil if the user approves of exactly this. Every call is a new question.
func (g *Gate) Ask(ctx context.Context, r tool.Request) error {
	if err := r.Check(); err != nil {
		return err
	}
	if g.Show == nil {
		return ErrNobody
	}
	g.one.Lock()
	defer g.one.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	reply := make(chan bool, 1)
	g.mu.Lock()
	g.reply, g.since = reply, time.Now()
	g.mu.Unlock()
	if !g.Show(&r) {
		g.mu.Lock()
		g.reply = nil
		g.mu.Unlock()
		return ErrNobody
	}
	late := time.NewTimer(Patience)
	defer late.Stop()
	err, decision := ErrNo, "no"
	select {
	case yes := <-reply:
		if yes {
			err, decision = nil, "yes"
		}
	case <-late.C:
		err, decision = ErrLate, "no answer"
	case <-ctx.Done():
		err, decision = context.Cause(ctx), "stopped"
	}
	g.mu.Lock()
	g.reply = nil
	g.mu.Unlock()
	g.Show(nil)
	if g.Note != nil {
		g.Note(Entry{time.Now(), r.Title, r.Text, r.Place, decision})
	}
	return err
}

// Answer is the user's reply. It reports whether there was a question that took it. Only
// what the user does with their own hands may call it with yes.
func (g *Gate) Answer(yes bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.reply == nil || yes && time.Since(g.since) < Settle {
		return false
	}
	select {
	case g.reply <- yes:
		return true
	default: // answered already
		return false
	}
}
