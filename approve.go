package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"swoop/internal/dirs"
	"swoop/internal/gate"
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
		s.desk.Gate.Answer(false)
		return len(strings.Fields(said)) == 1 // else it says what to do instead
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
