package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const haltText = "Not executed: an earlier computer action in this turn failed."

var errHalted = errors.New(haltText)

// runner executes one batch of actions in order, stopping at the first failure.
type runner struct {
	desk   *Desktop
	log    io.Writer
	start  time.Time // when the model was asked
	n      int
	first  float64 // ms from start to the first finished action
	failed bool
	dirty  bool
	halt   error // set when the whole run must stop, not just this batch
}

func (r *runner) run(ctx context.Context, name string, input json.RawMessage) (Result, error) {
	r.n++
	if r.n == 1 {
		if err := r.desk.CheckTakeover(); err != nil {
			r.failed, r.halt = true, err
		}
	}
	if r.failed || ctx.Err() != nil {
		return Result{}, errHalted
	}
	if r.dirty {
		r.desk.settleBetween(ctx)
	}
	began := time.Now()
	res, err := r.desk.Do(ctx, name, input)
	r.desk.did(name, input, err)
	if r.first == 0 {
		r.first = ms(time.Since(r.start))
	}
	fmt.Fprintf(r.log, "  %6.0fms  %s %s (%.0fms)\n", ms(began.Sub(r.start)), name, clip(string(input), 90), ms(time.Since(began)))
	if err != nil {
		r.failed = true
		return Result{}, err
	}
	r.dirty = touches[name]
	return res, nil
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
	results []Result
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
			var res Result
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
