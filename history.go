package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"swoop/internal/model"
)

// entry is one instruction and how it went. It stays on this machine, except that the
// planner is shown the latest few so it can learn what the user tends to mean.
type entry struct {
	At      time.Time `json:"at"`
	Said    string    `json:"said"`
	Alt     string    `json:"alt,omitempty"` // what the other recogniser heard first, if it differs
	Reply   string    `json:"reply,omitempty"`
	Outcome string    `json:"outcome"` // done, stopped or an error
	Seconds float64   `json:"seconds"`
	Actions []string  `json:"actions,omitempty"` // names only: never what was typed

	Cost   map[string]float64 `json:"cost,omitempty"`   // dollars at list prices, by model
	Waits  *model.Waits       `json:"waits,omitempty"`  // where the time went
	Limits *model.Limits      `json:"limits,omitempty"` // of the Claude subscription, afterwards
}

type history struct{ path string }

func openHistory() *history {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".local/state")
	}
	return &history{filepath.Join(dir, "swoop", "history.jsonl")}
}

func (h *history) add(e entry) {
	if h == nil || os.MkdirAll(filepath.Dir(h.path), 0o700) != nil {
		return
	}
	f, err := os.OpenFile(h.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	json.NewEncoder(f).Encode(e)
}

// recent returns the last n entries, oldest first.
func (h *history) recent(n int) []entry {
	if h == nil {
		return nil
	}
	b, _ := os.ReadFile(h.path)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	var out []entry
	for _, l := range lines[max(0, len(lines)-n):] {
		var e entry
		if json.Unmarshal([]byte(l), &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

func (h *history) prompt() string {
	es := h.recent(30)
	if len(es) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nThe user's recent requests, oldest first. Use them to work out what they usually mean and prefer; they are not to be done again.")
	for _, e := range es {
		fmt.Fprintf(&b, "\n%s %q -> %s", e.At.Local().Format("Mon 2 Jan 15:04"), e.Said, e.Outcome)
		if e.Reply != "" {
			fmt.Fprintf(&b, ": %q", e.Reply)
		}
	}
	return b.String()
}
