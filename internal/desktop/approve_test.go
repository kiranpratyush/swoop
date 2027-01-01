package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"swoop/internal/gate"
	"swoop/internal/platform"
	"swoop/internal/tool"
)

// asked is a desktop with a terminal in front, whose user answers as told.
func asked(t *testing.T, answer func(*pair, *Desktop, tool.Request) bool) (*pair, *Desktop, *[]string) {
	t.Helper()
	settle := gate.Settle
	gate.Settle = 0
	t.Cleanup(func() { gate.Settle = settle })
	p := newPair()
	p.ws = append(p.ws, platform.Window{ID: "term", Class: "foot", Title: "zsh", Monitor: "A"})
	p.focus("term")
	d, err := Open(Config{MaxLong: 640, Quality: 50, Takeover: true}, p)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	d.Gate.Show = func(r *tool.Request) bool {
		if r != nil {
			seen = append(seen, r.Text)
			go func() { d.Gate.Answer(answer(p, d, *r)) }()
		}
		return true
	}
	return p, d, &seen
}

func TestTerminalNeedsApproval(t *testing.T) {
	yes := false
	p, d, seen := asked(t, func(*pair, *Desktop, tool.Request) bool { return yes })
	do := func(ctx context.Context, name, in string) error {
		_, err := d.Do(ctx, name, json.RawMessage(in))
		return err
	}
	bg := context.Background()
	if err := do(bg, "type", `{"text":"rm -rf x"}`); !errors.Is(err, gate.ErrNo) || p.typed["term"] != "" {
		t.Errorf("typed %q, %v", p.typed["term"], err)
	}
	for _, x := range [][2]string{{"key", `{"text":"Return"}`}, {"key", `{"text":"ctrl+v"}`}, {"hold_key", `{"text":"a","duration":0.1}`}} {
		if err := do(bg, x[0], x[1]); !errors.Is(err, gate.ErrNo) {
			t.Errorf("%s %s: %v", x[0], x[1], err)
		}
	}
	n := len(*seen)
	if err := do(bg, "key", `{"text":"Escape"}`); err != nil || len(*seen) != n {
		t.Error("asked about Escape:", err)
	}
	if err := do(Replay(bg), "type", `{"text":"ls"}`); err == nil || len(*seen) != n {
		t.Error("a habit typed into a terminal, or asked:", err)
	}
	if err := do(ByUser(bg), "type", `{"text":"mine"}`); err != nil || p.typed["term"] != "mine" {
		t.Error("the user's own words:", err, p.typed["term"])
	}
	if err := do(bg, "type", `{"text":"ls\u202e"}`); err == nil || len(*seen) != n {
		t.Error("hidden characters got as far as a question:", err)
	}
	yes = true
	if err := do(bg, "type", `{"text":"ls"}`); err != nil || p.typed["term"] != "minels" {
		t.Error(err, p.typed["term"])
	}
	n = len(*seen)
	p.Focus("mail")
	if err := do(bg, "type", `{"text":"hi"}`); err != nil || p.typed["mail"] != "hi" || len(*seen) != n {
		t.Error("typing elsewhere:", err, len(*seen)-n)
	}
}

// Clicking Allow moves the mouse, and with it, on some desktops, the focus.
func TestApprovedGoesWhereItWasMeant(t *testing.T) {
	p, d, _ := asked(t, func(p *pair, d *Desktop, _ tool.Request) bool {
		if err := d.in.Click(272, 1, 0); !errors.Is(err, gate.ErrFrozen) {
			t.Error("swoop can click while the user is asked:", err)
		}
		p.MoveCursor(600, 20)
		p.Focus("mail")
		return true
	})
	if _, err := d.Do(context.Background(), "type", json.RawMessage(`{"text":"ls"}`)); err != nil || p.typed["term"] != "ls" || p.typed["mail"] != "" {
		t.Error(err, p.typed)
	}
	if err := d.Interrupted(); err != nil {
		t.Error("answering counted as taking over:", err)
	}
	if d.Gate.Open() {
		t.Error("still asking")
	}
	time.Sleep(time.Millisecond)
}

// opens is a program that gets a terminal while it runs, as an editor does.
type opens struct {
	*pair
	open bool
}

func (o *opens) Shell(platform.Window) bool { return o.open }

func TestTerminalJustOpened(t *testing.T) {
	o := &opens{pair: newPair()}
	d, err := Open(Config{MaxLong: 640, Quality: 50}, o)
	if err != nil {
		t.Fatal(err)
	}
	w := platform.Window{ID: "editor", Class: "editor", PID: 7}
	if d.shell(w) {
		t.Fatal("there is no terminal yet")
	}
	if o.open = true; !d.shell(w) {
		t.Error("typing into a terminal that was just opened would not be asked about")
	}
}

func TestTrusted(t *testing.T) {
	p, d, seen := asked(t, func(*pair, *Desktop, tool.Request) bool { return false })
	d.Gate.Trust(true)
	long := strings.Repeat("a long line of a program\n", 60)
	in, _ := json.Marshal(map[string]string{"text": long})
	if _, err := d.Do(context.Background(), "type", in); err != nil || p.typed["term"] != long || len(*seen) != 0 {
		t.Error(err, len(p.typed["term"]), *seen)
	}
	d.Gate.Trust(false)
	if _, err := d.Do(context.Background(), "type", json.RawMessage(`{"text":"ls"}`)); !errors.Is(err, gate.ErrNo) || len(*seen) != 1 {
		t.Error("not asked again:", err)
	}
}

// What another agent wants to do is asked while swoop works. Its next action waits for the
// answer, and the mouse that gave it did not take over.
func TestAside(t *testing.T) {
	p, d, _ := asked(t, func(*pair, *Desktop, tool.Request) bool { return true })
	p.Focus("mail")
	bg := context.Background()
	if _, err := d.Observe(bg, false, true); err != nil {
		t.Fatal(err)
	}
	open, answer, over := make(chan bool), make(chan bool), make(chan error, 1)
	go func() {
		over <- d.Aside(bg, func() error { close(open); <-answer; return nil })
	}()
	<-open
	typed := make(chan error, 1)
	go func() {
		_, err := d.Do(bg, "type", json.RawMessage(`{"text":"hi"}`))
		typed <- err
	}()
	select {
	case err := <-typed:
		t.Fatal("it did not wait for the answer:", err)
	case <-time.After(100 * time.Millisecond):
	}
	p.MoveCursor(600, 20)
	close(answer)
	if err := <-over; err != nil {
		t.Error(err)
	}
	if err := <-typed; err != nil || p.typed["mail"] != "hi" {
		t.Error(err, p.typed)
	}
	if err := d.Interrupted(); err != nil {
		t.Error("answering counted as taking over:", err)
	}
	// Into another window meanwhile: the screen is the user's.
	err := d.Aside(bg, func() error {
		go func() {
			_, err := d.Do(bg, "type", json.RawMessage(`{"text":"no"}`))
			typed <- err
		}()
		time.Sleep(100 * time.Millisecond)
		p.Focus("term")
		return nil
	})
	if got := <-typed; err != nil || !errors.Is(got, ErrTakeover) || p.typed["term"] != "" {
		t.Error(err, got, p.typed)
	}
}
