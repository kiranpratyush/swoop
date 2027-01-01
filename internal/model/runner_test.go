package model

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"swoop/internal/dirs"
	"swoop/internal/tool"
)

func TestScannerAnyChunking(t *testing.T) {
	const in = `{"actions": [{"action":"type","text":"a } ] \" { b"}, {"action":"left_click","coordinate":[1,2]},{"action":"key","text":"\\"}]}`
	for size := 1; size <= len(in); size++ {
		s, got := &scanner{}, []string{}
		for i := 0; i < len(in); i += size {
			for _, o := range s.feed(in[i:min(i+size, len(in))]) {
				got = append(got, string(o))
			}
		}
		if len(got) != 3 || got[0] != `{"action":"type","text":"a } ] \" { b"}` || got[1] != `{"action":"left_click","coordinate":[1,2]}` || got[2] != `{"action":"key","text":"\\"}` {
			t.Fatalf("chunk size %d: %q", size, got)
		}
	}
}

func TestSaysThatItIsWriting(t *testing.T) {
	t0 := time.Now()
	w := writing{since: t0}
	var told []int
	for tenth := range 45 {
		if w.due(t0.Add(time.Duration(tenth) * 100 * time.Millisecond)) {
			told = append(told, tenth)
		}
	}
	if !slices.Equal(told, []int{20, 30, 40}) {
		t.Errorf("told after %v tenths of a second", told)
	}
}

// A fault in a tool fails that action, and leaves a trace of where it was.
func TestFaultInAToolIsAnError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("LOCALAPPDATA", dir)
	env := &faulty{}
	r := &runner{env: env, log: io.Discard}
	b := newBatch(context.Background(), r, nil)
	b.offer(0, json.RawMessage(`{"action":"draw","svg":"a secret"}`))
	b.offer(1, json.RawMessage(`{"action":"draw"}`))
	b.finish()
	<-b.done
	if len(b.errs) != 2 || b.errs[0] == nil || !strings.Contains(b.errs[0].Error(), "draw failed because of a fault") || !errors.Is(b.errs[1], errHalted) {
		t.Fatal(b.errs)
	}
	if env.did == nil {
		t.Error("the journal does not know of it")
	}
	s, err := os.ReadFile(filepath.Join(dirs.State(), "swoop", "crash.txt"))
	if err != nil || !strings.Contains(string(s), "faulty") || strings.Contains(string(s), "a secret") {
		t.Errorf("%v: %s", err, s)
	}
}

type faulty struct {
	tool.Env
	did error
}

func (*faulty) Tools() []tool.Tool { return nil }

// The mouse stops only what uses the screen, and only before swoop itself has moved it.
func TestMouseMoved(t *testing.T) {
	for _, x := range []struct {
		names []string
		done  int
		halt  bool
	}{
		{[]string{"notes", "notes", finish}, 2, false},
		{[]string{"click"}, 0, true},
		{[]string{"notes", "click", "notes"}, 1, true},
		{[]string{"unknown"}, 0, true},
		{[]string{finish}, 0, false},
	} {
		env := &moved{}
		r := &runner{env: env, log: io.Discard}
		for _, n := range x.names {
			r.run(context.Background(), n, json.RawMessage(`{"text":"done"}`))
		}
		if env.done != x.done || (r.halt != nil) != x.halt {
			t.Errorf("%v: %d done, %v", x.names, env.done, r.halt)
		}
	}
}

type moved struct {
	tool.Env
	done int
}

func (*moved) Tools() []tool.Tool {
	none := func(context.Context, struct{}) (tool.Result, error) { return tool.OK, nil }
	return []tool.Tool{tool.With(tool.New("notes", "", "", none), tool.Traits{Quiet: true}), tool.With(tool.New("click", "", "", none), tool.Traits{Hands: true})}
}
func (*moved) Interrupted() error                 { return errors.New("moved") }
func (*moved) Settle(context.Context, string)     {}
func (*moved) Did(string, json.RawMessage, error) {}
func (m *moved) Do(context.Context, string, json.RawMessage) (tool.Result, error) {
	m.done++
	return tool.OK, nil
}

func (*faulty) Interrupted() error                           { return nil }
func (*faulty) Settle(context.Context, string)               {}
func (f *faulty) Did(_ string, _ json.RawMessage, err error) { f.did = err }
func (*faulty) Do(context.Context, string, json.RawMessage) (tool.Result, error) {
	var p *struct{ x int }
	return tool.Result{Text: string(rune(p.x))}, nil
}
