package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"swoop/internal/loop"
)

// The desktop keeps a short journal of the current instruction, so that a planner can
// follow along and leave advice for the next screenshot without anyone waiting for it.

func (d *Desktop) Begin() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.advice, d.log, d.script, d.turns, d.still = "", nil, nil, 0, 0
	d.spoilt = false
	select {
	case <-d.viewed:
	default:
	}
}

func (d *Desktop) did(name string, input json.RawMessage, err error) {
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
	d.mu.Lock()
	defer d.mu.Unlock()
	d.log = append(d.log, line)
	if err != nil {
		d.spoilt = true
	}
	d.script = append(d.script, Step{name, append(json.RawMessage(nil), input...)})
}

// viewedAs records an observation and hands over any advice waiting for it.
func (d *Desktop) viewedAs(o *Observation, acted bool) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.last = loop.View{JPEG: o.JPEG, Note: o.Note}
	if acted {
		d.turns++
		d.still++
		if o.Changed {
			d.still = 0
		}
	}
	select {
	case d.viewed <- struct{}{}:
	default:
	}
	advice := d.advice
	d.advice = ""
	return advice
}

func (d *Desktop) Advise(s string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.advice = strings.Join(strings.Fields(s), " ") // one line, so it cannot blur into the window list
}

func (d *Desktop) LastView() loop.View {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.last
}

// Consult sets who answers ask_planner.
func (d *Desktop) Consult(ask func(context.Context, string) (string, error)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.consult = ask
}

func (d *Desktop) Viewed() <-chan struct{} { return d.viewed }
func (d *Desktop) DryRun() bool            { return d.cfg.DryRun }

func (d *Desktop) Progress() (turns, still int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.turns, d.still
}

// Journal is what was done, newest last.
func (d *Desktop) Journal() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.log) == 0 {
		return "(no actions)"
	}
	return strings.Join(d.log[max(0, len(d.log)-25):], "\n")
}

// Deeds names the actions taken for the current instruction, without their contents.
func (d *Desktop) Deeds() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, len(d.log))
	for i, l := range d.log {
		out[i], _, _ = strings.Cut(l, " ")
	}
	return out
}
