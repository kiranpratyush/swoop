package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"swoop/internal/dirs"
	"swoop/internal/gate"
	"swoop/internal/handover"
	"swoop/internal/speech"
	"swoop/internal/tool"
	"swoop/internal/ui"
)

// ask puts a question of the gate on the panel and in the terminal; nil takes it away. It
// reports whether there is anybody to answer.
func (s *session) ask(r *tool.Request) bool {
	if r == nil {
		s.ui.Ask(ui.Question{})
		return true
	}
	if s.ui == nil && s.alone.Load() {
		return false
	}
	where := ""
	if r.Place != "" {
		where = "in " + home(r.Place)
	}
	s.ui.Ask(ui.Question{Title: r.Title, Text: r.Text, Place: where})
	fmt.Fprintf(os.Stderr, "\r\033[K%s %s\n    %s\n  Allow this? Type yes or no.\n", r.Title, where, strings.ReplaceAll(r.Text, "\n", "\n    "))
	return true
}

func home(path string) string {
	if h, err := os.UserHomeDir(); err == nil && (path == h || strings.HasPrefix(path, h+string(filepath.Separator))) {
		return "~" + path[len(h):]
	}
	return path
}

var (
	refusal  = regexp.MustCompile(`^(?:no|nope|deny|refuse|cancel|never|don'?t|do not)\b`)
	approval = regexp.MustCompile(`^(?:y|yes|yeah|yep|allow|allow it|approve|go ahead|do it|run it)$`)
)

// answers takes what the user says while they are asked for approval, if it is an answer.
// A no counts however it comes. A yes has to be typed, or clicked on the panel: a voice may
// be somebody else's, or come out of the speakers.
func (s *session) answers(e event) bool {
	if !s.desk.Gate.Open() || e.text == "" {
		return false
	}
	said := strings.Trim(strings.ToLower(e.text), " .!,")
	switch {
	case approval.MatchString(said):
		if !e.hand {
			s.ui.Insist("A voice is not enough: click Allow, or type yes.")
		} else if !s.desk.Gate.Answer(true) {
			s.ui.Insist("That came too soon to be meant for this. Again?")
		}
		return true
	case speech.Filler(e.text, false):
		if !speech.Filler(e.text, true) { // "okay"
			s.ui.Insist("To allow it, click the button or type yes.")
		}
		return true
	case refusal.MatchString(said):
		if s.open != nil { // the agent is told what it should do instead
			if len(strings.Fields(said)) > 1 {
				s.open.said = e.text
			}
			s.desk.Gate.Answer(false)
			return true
		}
		s.desk.Gate.Answer(false)
		return len(strings.Fields(said)) == 1 // else it says what to do instead
	}
	if s.open != nil { // that has nothing to do with it, so it is asked again afterwards
		return false
	}
	s.desk.Gate.Answer(false) // they want something else
	return false
}

// keepDecision adds to the record of what the user was asked and what they decided.
func keepDecision(e gate.Entry) {
	dir := filepath.Join(dirs.State(), "swoop")
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "approvals.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	json.NewEncoder(f).Encode(e)
}

// permission is something that another agent wants to do, beside what swoop does itself. The
// user is asked between requests: while a question is open swoop's own hands are tied.
type permission struct {
	ctx     context.Context
	request tool.Request
	reply   chan error
	said    string // by the user, on saying no
	putOff  context.CancelCauseFunc
}

var errLater = errors.New("put off")

// permit asks the user on behalf of another agent, and waits for as long as it takes.
func (s *session) permit(ctx context.Context, r tool.Request) error {
	return s.allow(ctx, func(ctx context.Context, r tool.Request) error {
		q := &permission{ctx: ctx, request: r, reply: make(chan error, 1)}
		select {
		case s.permits <- q:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
		select {
		case err := <-q.reply:
			return err
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}, r)
}

// allow has it asked, unless the user trusts, and words a refusal for another agent.
func (s *session) allow(ctx context.Context, ask func(context.Context, tool.Request) error, r tool.Request) error {
	if s.desk.Gate.Passes(r) {
		return nil
	}
	if err := r.Check(); err != nil {
		return err
	}
	err := ask(ctx, r)
	if errors.Is(err, gate.ErrNo) {
		return handover.Refusal{}
	}
	return err
}

// put asks for a permission, without waiting for the answer.
func (s *session) put(q *permission) {
	ctx, cancel := context.WithCancelCause(q.ctx)
	q.putOff, s.open = cancel, q
	go func() { s.settled <- s.desk.Gate.Ask(ctx, q.request) }()
}

// settle passes on what became of it.
func (s *session) settle(err error) {
	q := s.open
	s.open = nil
	q.putOff(nil)
	switch {
	case errors.Is(err, errLater), errors.Is(err, gate.ErrLate): // the work can wait for the user
		s.later = append(s.later, q)
	case errors.Is(err, gate.ErrNo):
		q.reply <- handover.Refusal{Said: q.said}
	default:
		q.reply <- err
	}
}

// postpone takes an open permission away while swoop has something else to do.
func (s *session) postpone() {
	if s.open != nil {
		s.open.putOff(errLater)
		s.settle(<-s.settled)
	}
}

// reopen asks again for what was put off, if it is still wanted.
func (s *session) reopen() {
	for s.open == nil && len(s.later) > 0 {
		q := s.later[0]
		s.later = s.later[1:]
		if q.ctx.Err() == nil {
			s.put(q)
		}
	}
}

// waiting are the jobs of other agents that wait for an answer.
func (s *session) waiting() []handover.Job {
	if s.others == nil {
		return nil
	}
	return s.others.Questions()
}

// question shows what another agent wants to know. Whatever the user says next is judged
// with that in mind.
func (s *session) question(j handover.Job) {
	fmt.Fprintf(os.Stderr, "\r\033[K%s asks: %s\n", j.Agent, j.Question)
	s.tell(j.Agent+" asks: "+j.Question, false)
	s.asked = time.Now()
}
