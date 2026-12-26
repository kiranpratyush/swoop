package model

import (
	"fmt"
	"maps"
	"math"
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
	Waits
}

// Waits says where the time of a request went, in seconds.
type Waits struct {
	Model  float64 `json:"model"`  // all turns of the hands together
	Worst  float64 `json:"worst"`  // the slowest of them
	Acting float64 `json:"acting"` // actions, and waiting for the screen to settle
}

func waitedFor(model, acting time.Duration) {
	waits.Lock()
	defer waits.Unlock()
	waits.Model += model.Seconds()
	waits.Worst = max(waits.Worst, model.Seconds())
	waits.Acting += acting.Seconds()
}

// Waited returns the waits since the last call.
func Waited() Waits {
	waits.Lock()
	defer waits.Unlock()
	w := waits.Waits
	waits.Waits = Waits{}
	for _, f := range []*float64{&w.Model, &w.Worst, &w.Acting} {
		*f = math.Round(*f*10) / 10
	}
	return w
}
