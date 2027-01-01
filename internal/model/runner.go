package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"swoop/internal/dirs"
	"swoop/internal/tool"
)

const haltText = "Not executed: an earlier computer action in this turn failed."

var errHalted = errors.New(haltText)

// runner executes one batch of actions in order, stopping at the first failure.
type runner struct {
	env    tool.Env
	grid   bool // places come on Gemini's grid
	log    io.Writer
	start  time.Time // when the model was asked
	n      int
	hands  bool    // something has used the screen
	first  float64 // ms from start to the first finished action
	failed bool
	last   string        // the action before
	acts   int           // how many were carried out
	did    []string      // their names, and that of one that failed
	broke  string        // the one that failed
	waited time.Duration // how long the wait action took
	asked  time.Duration // how long the user took to allow things
	final  string        // the reply that came along with the actions
	halt   error         // set when the whole run must stop, not just this batch
}

func (r *runner) run(ctx context.Context, name string, input json.RawMessage) (tool.Result, error) {
	r.n++
	if !r.hands && !r.failed && r.needsHands(name) {
		r.hands = true // from here on swoop may have moved the mouse itself
		if err := r.env.Interrupted(); err != nil {
			r.failed, r.halt = true, err
		}
	}
	if r.failed || ctx.Err() != nil {
		return tool.Result{}, errHalted
	}
	r.final = "" // something follows it, so it was not final
	if name == finish {
		var a struct{ Text string }
		if err := json.Unmarshal(input, &a); err != nil {
			r.failed = true
			return tool.Result{}, err
		}
		r.final = strings.TrimSpace(a.Text)
		return tool.OK, nil
	}
	if r.grid {
		input = offGrid(r.env, input)
	}
	if r.last != "" {
		r.env.Settle(ctx, r.last)
	}
	began, asked := time.Now(), askedOf(r.env)
	res, err := attempt(ctx, r.env, name, input)
	r.asked += askedOf(r.env) - asked
	r.env.Did(name, input, err)
	r.did = append(r.did, name)
	if name == "wait" {
		r.waited += time.Since(began)
	}
	if r.first == 0 {
		r.first = ms(time.Since(r.start))
	}
	fmt.Fprintf(r.log, "  %6.0fms  %s %s (%.0fms)\n", ms(began.Sub(r.start)), name, clip(string(input), 90), ms(time.Since(began)))
	if err != nil {
		r.failed, r.broke = true, name
		return tool.Result{}, err
	}
	r.last = name
	r.acts++
	return res, nil
}

// needsHands reports that an action uses the screen, which the user may have taken over. What
// only asks another program for something, or replies, does not get into their way.
func (r *runner) needsHands(name string) bool {
	if name == finish {
		return false
	}
	t := tool.Find(r.env.Tools(), name)
	if t == nil {
		return true
	}
	is := tool.TraitsOf(t)
	return is.Hands || is.Writes || is.Changes || is.Page != nil
}

// askedOf is how long an Env has waited for the user's approval so far, if it ever does.
func askedOf(env tool.Env) time.Duration {
	if a, ok := env.(interface{ Asked() time.Duration }); ok {
		return a.Asked()
	}
	return 0
}

// attempt carries out an action. A fault in a tool is told to the model like any other
// failure, so that it can go another way: it must not take the whole program down.
func attempt(ctx context.Context, env tool.Env, name string, input json.RawMessage) (res tool.Result, err error) {
	defer func() {
		if what := recover(); what != nil {
			res, err = tool.Result{}, fmt.Errorf("%s failed because of a fault in swoop itself (%v); do it another way", name, what)
			if f := report(name, what, debug.Stack()); f != "" {
				fmt.Fprintf(os.Stderr, "\r\033[KA fault in swoop: %v. Where it happened is in %s\n", what, f)
			}
		}
	}()
	return env.Do(ctx, name, input)
}

// report keeps where a fault happened, for whoever mends it. What the action was given
// stays out, since that may be private.
func report(name string, what any, stack []byte) string {
	dir := filepath.Join(dirs.State(), "swoop")
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	file := filepath.Join(dir, "crash.txt")
	if s, err := os.Stat(file); err == nil && s.Size() > 1<<20 {
		os.Remove(file)
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return ""
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  %s/%s  %s: %v\n%s\n", time.Now().Format(time.DateTime), runtime.GOOS, runtime.GOARCH, name, what, stack)
	return file
}

// finish is an action that is none: the model's reply, given along with the last actions
// of a request, so that the user need not wait for another turn just to read it.
const finish = "finish"

var finishTool = tool.New(finish, "Reply to the user and end, once the actions before it are carried out.", `
- finish (text: your reply) may be the last action of a turn. The user then gets your reply as soon as the actions before it are through, without waiting for another turn of yours. Use it whenever these actions complete the request and you need not see the result: opening, closing, switching, playing, saving. Do not use it if the reply depends on what will be on the screen, if a part of the request is left, or if the actions may well miss. If one of them fails or nothing changes, you get another turn as usual.`,
	func(context.Context, struct{ Text string }) (tool.Result, error) { return tool.OK, nil }, tool.Str("text", "finish: your reply to the user"))

func toolsOf(env tool.Env) []tool.Tool { return append(slices.Clip(env.Tools()), finishTool) }

// over returns the reply if the run can end here: all went well, the actions had an
// effect, and nobody has said anything that the model does not know of yet.
func (r *runner) over(seen *tool.Seen) (string, bool) {
	ok := r.final != "" && !r.failed && !seen.Told && (seen.Changed || r.acts == 0)
	return r.final, ok
}

// batch runs actions while they are still being streamed. The same list also arrives
// complete in the tool call itself, so actions are offered by index and run only once.
type batch struct {
	mu     sync.Mutex
	seen   int
	closed bool
	queue  chan json.RawMessage
	done   chan struct{}

	r       *runner
	results []tool.Result
	errs    []error
}

func newBatch(ctx context.Context, r *runner, after *batch) *batch {
	b := &batch{r: r, queue: make(chan json.RawMessage, 256), done: make(chan struct{})}
	go func() {
		defer close(b.done)
		if after != nil {
			<-after.done
		}
		for raw := range b.queue {
			var a struct{ Action string }
			err := json.Unmarshal(raw, &a)
			var res tool.Result
			if err == nil {
				res, err = r.run(ctx, a.Action, raw)
			}
			b.results, b.errs = append(b.results, res), append(b.errs, err)
		}
	}()
	return b
}

func (b *batch) offer(i int, raw json.RawMessage) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || i != b.seen || i >= cap(b.queue) {
		return
	}
	b.seen++
	b.queue <- append(json.RawMessage(nil), raw...)
}

func (b *batch) finish() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed {
		b.closed = true
		close(b.queue)
	}
}

// writing says when to tell the user that an action is still being written: a long text,
// such as a program, takes the model many seconds, in which nothing else can be seen.
type writing struct{ since, told time.Time }

func (w *writing) due(now time.Time) bool {
	if now.Sub(w.since) < 2*time.Second || now.Sub(w.told) < time.Second {
		return false
	}
	w.told = now
	return true
}

// scanner pulls complete objects out of {"actions":[{...},{...}]} as text streams in.
type scanner struct {
	depth    int
	inString bool
	escaped  bool
	cur      []byte
}

func (s *scanner) feed(text string) []json.RawMessage {
	var out []json.RawMessage
	for i := range len(text) {
		c := text[i]
		if s.depth >= 3 || (s.depth == 2 && c == '{') {
			s.cur = append(s.cur, c)
		}
		switch {
		case s.escaped:
			s.escaped = false
		case s.inString:
			if c == '\\' {
				s.escaped = true
			} else if c == '"' {
				s.inString = false
			}
		case c == '"':
			s.inString = true
		case c == '{' || c == '[':
			s.depth++
		case c == '}' || c == ']':
			s.depth--
			if s.depth == 2 && c == '}' {
				if json.Valid(s.cur) {
					out = append(out, s.cur)
				}
				s.cur = nil
			}
		}
	}
	return out
}
