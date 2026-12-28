package model

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// Limits is how much of a Claude subscription is used up, by anything, as shares of 1.
type Limits struct {
	Hours5 float64 `json:"five_hours"`
	Week   float64 `json:"week"`
}

// spent adds up what requests cost, at list prices, whichever way the model is reached.
var spent struct {
	sync.Mutex
	dollars map[string]float64
	limits  Limits
}

func spend(model string, dollars float64) {
	if dollars <= 0 {
		return
	}
	spent.Lock()
	defer spent.Unlock()
	if spent.dollars == nil {
		spent.dollars = map[string]float64{}
	}
	spent.dollars[model] += dollars
}

// Spent returns the dollars per model since the last call, and the latest known limits.
func Spent() (map[string]float64, Limits) {
	spent.Lock()
	defer spent.Unlock()
	d := maps.Clone(spent.dollars)
	clear(spent.dollars)
	return d, spent.limits
}

// UsedUp says when so little of the Claude plan is left that a job nobody watches should
// not take the rest.
func UsedUp() error {
	spent.Lock()
	defer spent.Unlock()
	if u := spent.limits.Hours5; u >= 0.95 {
		return fmt.Errorf("%.0f%% of your Claude plan's 5-hour limit is used", u*100)
	}
	return nil
}

// Dollars per million tokens: new input, input written to the cache, read from it, output.
var prices = []struct {
	model                string
	in, write, read, out float64
}{
	{"claude-haiku-5-5", 0.10, 0.125, 0.01, 0.50},
	{"claude-sonnet-5-6", 2, 2.50, 0.10, 10},
	{"claude-opus-5-6", 4, 5, 0.20, 20},
	{"deepseek-flash", 0.15, 0, 0.003, 0.60},
}

func bill(model string, u anthropic.Usage, now time.Time) {
	for _, p := range prices {
		if !strings.HasPrefix(model, p.model) {
			continue
		}
		in, cached := u.InputTokens, u.CacheReadInputTokens
		k := 1.0
		switch {
		case strings.HasPrefix(model, "deepseek") && peak(now):
			k = 2
		case strings.Contains(model, "haiku") && in+cached+u.CacheCreationInputTokens > 100_000:
			k = 5
		}
		spend(model, k*(float64(in)*p.in+float64(u.CacheCreationInputTokens)*p.write+float64(cached)*p.read+float64(u.OutputTokens)*p.out)/1e6)
		return
	}
}

// peak is when DeepSeek charges double. Chinese holidays, when it does not, are ignored.
func peak(t time.Time) bool {
	t = t.UTC()
	h := t.Hour()
	return t.Weekday() != time.Saturday && t.Weekday() != time.Sunday && (h >= 1 && h < 4 || h >= 6 && h < 10)
}

var waits struct {
	sync.Mutex
	steps []Step
}

// Step is one round trip of the hands: how long the model took, then what it did. It
// holds the names of the actions only, never what was typed or where.
type Step struct {
	Model   float64  `json:"model"`             // seconds until the model had answered
	Acting  float64  `json:"acting,omitempty"`  // actions, and waiting for the screen to settle
	Waiting float64  `json:"waiting,omitempty"` // the part of acting that the wait action took
	Asked   float64  `json:"asked,omitempty"`   // the part of acting in which the user was asked to allow it
	Did     []string `json:"did,omitempty"`
	Failed  string   `json:"failed,omitempty"` // the action that failed
	Same    bool     `json:"same,omitempty"`   // nothing changed on the screen
	Cut     bool     `json:"cut,omitempty"`    // the user broke in
	In      int64    `json:"in,omitempty"`     // tokens in the conversation
}

// Waits says where the time of a request went, in seconds.
type Waits struct {
	Model   float64 `json:"model"`             // all turns of the hands together
	Worst   float64 `json:"worst"`             // the slowest of them
	Acting  float64 `json:"acting"`            // actions, and waiting for the screen to settle
	Waiting float64 `json:"waiting,omitempty"` // the part of it that the wait action took
	Asked   float64 `json:"asked,omitempty"`   // the part of it in which the user was asked to allow something
	Planner float64 `json:"planner,omitempty"` // the reply was there, but the planner was still at it
	Paused  float64 `json:"paused,omitempty"`  // between two looks of a job that goes on
	Turns   int     `json:"turns,omitempty"`
	Failed  int     `json:"failed,omitempty"`  // turns in which an action failed
	Same    int     `json:"same,omitempty"`    // turns that changed nothing
	Retried int     `json:"retried,omitempty"` // turns that repeat an action of such a turn before them
}

// maxSteps bounds what one request can leave in the history.
const maxSteps = 200

func note(s Step) {
	waits.Lock()
	defer waits.Unlock()
	waits.steps = append(waits.steps, s)
}

func tenth(f float64) float64 { return math.Round(f*10) / 10 }

// Waited returns the steps since the last call, and what they come to. Of very many only
// the last are returned, but all are counted.
func Waited() (Waits, []Step) {
	waits.Lock()
	steps := waits.steps
	waits.steps = nil
	waits.Unlock()
	w := Waits{Turns: len(steps)}
	for i := range steps {
		s := &steps[i]
		w.Model, w.Worst = w.Model+s.Model, max(w.Worst, s.Model)
		w.Acting, w.Waiting = w.Acting+s.Acting, w.Waiting+s.Waiting
		w.Asked += s.Asked
		if s.Failed != "" {
			w.Failed++
		}
		if s.Same {
			w.Same++
		}
		if i > 0 && steps[i-1].vain(s.Did) {
			w.Retried++
		}
		s.Model, s.Acting, s.Waiting, s.Asked = tenth(s.Model), tenth(s.Acting), tenth(s.Waiting), tenth(s.Asked)
	}
	w.Model, w.Worst, w.Acting, w.Waiting = tenth(w.Model), tenth(w.Worst), tenth(w.Acting), tenth(w.Waiting)
	w.Asked = tenth(w.Asked)
	return w, steps[max(0, len(steps)-maxSteps):]
}

// vain reports whether did repeats something that came to nothing in s.
func (s Step) vain(did []string) bool {
	if s.Failed != "" {
		return slices.Contains(did, s.Failed)
	}
	return s.Same && slices.ContainsFunc(did, func(d string) bool { return slices.Contains(s.Did, d) })
}
