package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"swoop/internal/loop"
)

// Diary follows one request, so that a planner can keep up and leave advice for the
// model's next look without anyone waiting for it. An Env embeds one, and is most of the
// way to being a loop.World.
type Diary struct {
	mu      sync.Mutex
	advice  string
	heard   []string // what the user said meanwhile
	added   []string // the same, since the request began
	last    loop.View
	log     []string
	turns   int
	still   int
	viewed  chan struct{}
	consult func(context.Context, string) (string, error)
	script  []Step
	spoilt  bool // part of it failed
}

// Step is one action that can be repeated.
type Step struct {
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func NewDiary() *Diary { return &Diary{viewed: make(chan struct{}, 1)} }

// AskPlanner is the tool with which the hands ask for advice.
func (j *Diary) AskPlanner() Tool {
	type args struct{ Text string }
	return New("ask_planner", "Ask the stronger model beside you for advice.", "", func(ctx context.Context, a args) (Result, error) {
		j.mu.Lock()
		ask := j.consult
		j.mu.Unlock()
		if ask == nil {
			return Result{}, errors.New("no planner is available; use your own judgement")
		}
		s, err := ask(ctx, a.Text)
		return Result{Text: s}, err
	}, Str("text", "your question, with what you know"))
}

// Script is what was done for the current request, or nothing if part of it failed.
func (j *Diary) Script() []Step {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.spoilt {
		return nil
	}
	return j.script
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (j *Diary) Begin() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.advice, j.log, j.script, j.turns, j.still, j.added = "", nil, nil, 0, 0, nil
	j.spoilt = false
	select {
	case <-j.viewed:
	default:
	}
}

func (j *Diary) Did(name string, input json.RawMessage, err error) {
	line := name
	var a map[string]any
	if json.Unmarshal(input, &a) == nil {
		delete(a, "action")
		if b, _ := json.Marshal(a); len(a) > 0 {
			line += " " + clip(string(b), 160)
		}
	}
	if err != nil {
		line += fmt.Sprintf(" (failed: %v)", err)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.log = append(j.log, line)
	if err != nil {
		j.spoilt = true
	}
	j.script = append(j.script, Step{name, append(json.RawMessage(nil), input...)})
}

// Viewing records what the model is about to see and hands over the words waiting for it:
// the planner's advice, and what the user said.
func (j *Diary) Viewing(full loop.View, acted, changed bool) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.last = full
	if acted {
		j.turns++
		j.still++
		if changed {
			j.still = 0
		}
	}
	select {
	case j.viewed <- struct{}{}:
	default:
	}
	var words string
	if j.advice != "" {
		words = "Planner: " + j.advice + "\n\n"
	}
	if len(j.heard) > 0 {
		words += "The user says meanwhile: " + strings.Join(j.heard, "\nand: ") + "\n(Take it into account, or ignore it if it was misheard or not meant for you; then go on with the job unless they call it off.)\n\n"
	}
	j.advice, j.heard = "", nil
	return words
}

// Overheard leaves the user's words for the model's next look.
func (j *Diary) Overheard(s string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.heard, j.added = append(j.heard, s), append(j.added, s)
}

// Unheard takes back those that no look came for.
func (j *Diary) Unheard() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	l := j.heard
	j.heard = nil
	return l
}

func (j *Diary) Advise(s string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.advice = strings.Join(strings.Fields(s), " ") // one line, so it cannot blur into the window list
}

func (j *Diary) LastView() loop.View {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.last
}

// Consult sets who answers the hands when they ask for advice.
func (j *Diary) Consult(ask func(context.Context, string) (string, error)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.consult = ask
}

func (j *Diary) Viewed() <-chan struct{} { return j.viewed }

func (j *Diary) Progress() (turns, still int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.turns, j.still
}

// Journal is what was done, newest last, and what the user said meanwhile.
func (j *Diary) Journal() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := "(no actions)"
	if len(j.log) > 0 {
		s = strings.Join(j.log[max(0, len(j.log)-25):], "\n")
	}
	if len(j.added) > 0 {
		s += "\n(Meanwhile the user said, some of it perhaps misheard: " + strings.Join(j.added[max(0, len(j.added)-8):], " / ") + ")"
	}
	return s
}

// Deeds names the actions taken for the current instruction, without their contents.
func (j *Diary) Deeds() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]string, len(j.log))
	for i, l := range j.log {
		out[i], _, _ = strings.Cut(l, " ")
	}
	return out
}
