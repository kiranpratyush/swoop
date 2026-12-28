package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"swoop/internal/speech"
	"swoop/internal/tool"
)

// habits remembers how requests were carried out, so that a request that went the same
// way twice needs no model the third time. It is stored on this machine only.
type habits struct {
	path string
	mu   sync.Mutex
	all  map[string]*habit
	last string // the phrase used or learnt most recently
}

type habit struct {
	Steps []tool.Step `json:"steps"`
	In    string      `json:"in"`   // the kind of window that had focus
	Seen  int         `json:"seen"` // how often a model did exactly this
	At    time.Time   `json:"at"`
}

const settled = 2 // identical runs before a habit is trusted

func openHabits(h *history) *habits {
	if h == nil {
		return nil
	}
	b := &habits{path: filepath.Join(filepath.Dir(h.path), "habits.json"), all: map[string]*habit{}}
	if raw, err := os.ReadFile(b.path); err == nil {
		json.Unmarshal(raw, &b.all)
	}
	if b.all == nil {
		b.all = map[string]*habit{}
	}
	return b
}

// amend matches words that say the last thing was wrong.
var amend = regexp.MustCompile(`^(no|nope|not|wrong|undo|revert|that's wrong|that is wrong|i said|i meant|go back)\b`)

// find returns the steps for a phrase, and drops a habit the user objects to.
func (h *habits) find(said, focus string) []tool.Step {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	key := speech.Clean(said)
	if amend.MatchString(key) && h.last != "" {
		delete(h.all, h.last)
		h.save()
	}
	h.last = ""
	b := h.all[key]
	if b == nil || b.Seen < settled || b.In != focus {
		return nil
	}
	h.last = key
	return b.Steps
}

// knows reports whether find has steps for a phrase, and changes nothing.
func (h *habits) knows(said, focus string) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.all[speech.Clean(said)]
	return b != nil && b.Seen >= settled && b.In == focus
}

func (h *habits) learn(said, focus string, steps []tool.Step) {
	key := speech.Clean(said)
	if h == nil || key == "" || len(steps) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.all[key]
	if b == nil || b.In != focus || !slices.EqualFunc(b.Steps, steps, func(x, y tool.Step) bool { return x.Name == y.Name && same(x.Input, y.Input) }) {
		b = &habit{Steps: steps, In: focus}
		h.all[key] = b
	}
	b.Seen, b.At, h.last = b.Seen+1, time.Now(), key
	for len(h.all) > 300 {
		oldest := ""
		for k, v := range h.all {
			if oldest == "" || v.At.Before(h.all[oldest].At) {
				oldest = k
			}
		}
		delete(h.all, oldest)
	}
	h.save()
}

func same(a, b json.RawMessage) bool {
	var x, y any
	json.Unmarshal(a, &x)
	json.Unmarshal(b, &y)
	p, _ := json.Marshal(x)
	q, _ := json.Marshal(y)
	return string(p) == string(q)
}

func (h *habits) save() {
	b, _ := json.MarshalIndent(h.all, "", " ")
	os.MkdirAll(filepath.Dir(h.path), 0o700)
	if os.WriteFile(h.path+".new", b, 0o600) == nil {
		os.Rename(h.path+".new", h.path)
	}
}
