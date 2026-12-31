package loop

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type script struct {
	says  []string
	heard []string
}

func (*script) Warm(context.Context) error { return nil }
func (*script) Close()                     {}
func (h *script) Run(_ context.Context, task string, _ <-chan string) (string, error) {
	h.heard = append(h.heard, task)
	s := h.says[0]
	h.says = h.says[1:]
	if e, ok := strings.CutPrefix(s, "error "); ok {
		if e == "turns" {
			return "", ErrTurns
		}
		return "", errors.New(e)
	}
	return s, nil
}

type watched struct {
	mu    sync.Mutex
	heard []string
	waits [][2]time.Duration
	turns int
	block bool
}

func (*watched) Begin() {}
func (w *watched) Overheard(s string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.heard = append(w.heard, s)
}
func (w *watched) Unheard() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	l := w.heard
	w.heard = nil
	return l
}
func (w *watched) Progress() (int, int) { return w.turns, 0 }
func (w *watched) Watch(ctx context.Context, a, b time.Duration) (bool, error) {
	w.waits = append(w.waits, [2]time.Duration{a, b})
	if w.block {
		<-ctx.Done()
		return false, ctx.Err()
	}
	return true, nil
}

func keepAt(h Hands, w Watcher) *Long {
	return &Long{Hands: h, World: w, Log: io.Discard, Max: time.Hour, Taken: func(err error) bool { return err.Error() == "mouse" }}
}

func TestLongKeepsAtIt(t *testing.T) {
	retry = []time.Duration{0, 0, 0}
	h := &script{says: []string{"ONGOING 100: guessed snake; next drawing", "ONGOING 100s: nothing new", "error timeout", "error turns", "ONGOING 0: guessed cat", "-", "We won."}}
	w := &watched{}
	l := keepAt(h, w)
	r, err := l.Run(context.Background(), "play until it ends", nil)
	if r != "We won." || err != nil || l.Stretches() != 7 {
		t.Fatal(r, err, l.Stretches())
	}
	for i, q := range h.heard[1:] {
		if !strings.HasPrefix(q, Resumed) || !strings.Contains(q, "play until it ends") || !strings.Contains(q, "guessed snake") {
			t.Errorf("message %d lacks the job or the notes: %s", i+1, q)
		}
	}
	if len(w.waits) < 2 || w.waits[1][0] <= w.waits[0][0] || w.waits[0][1] != 100*time.Second {
		t.Errorf("looking in vain must get rarer: %v", w.waits)
	}
}

func TestLongEnds(t *testing.T) {
	for _, x := range []struct {
		says []string
		want string
		err  bool
	}{
		{[]string{"Clicked."}, "Clicked.", false},
		{[]string{"error timeout"}, "", true}, // an ordinary request fails at once
		{[]string{"error mouse"}, "", true},
		{[]string{"ONGOING 5: x", "error mouse", "error mouse", "All done."}, "All done.", false},
		{[]string{"ONGOING 5: x", "error a", "error b", "error c", "error d"}, "", true},
		{[]string{"error turns", "error turns", "error turns", "error turns", "error turns", "error turns"}, "", true},
	} {
		h := &script{says: x.says}
		r, err := keepAt(h, &watched{}).Run(context.Background(), "x", nil)
		if r != x.want || (err != nil) != x.err || len(h.says) != 0 {
			t.Errorf("%q: %q %v, %d left", x.says, r, err, len(h.says))
		}
	}
	l := keepAt(&script{says: []string{"ONGOING 5: half of it"}}, &watched{})
	l.Spent = func() error { return errors.New("96% is used") }
	if r, _ := l.Run(context.Background(), "x", nil); !strings.Contains(r, "96%") || !strings.Contains(r, "half of it") {
		t.Error(r)
	}
}

func TestLongListensWhileWaiting(t *testing.T) {
	h := &script{says: []string{"ONGOING 600: waiting for the build", "Two of five are done."}}
	w := &watched{block: true}
	steer := make(chan string, 1)
	time.AfterFunc(20*time.Millisecond, func() { steer <- "how far is it?" })
	r, err := keepAt(h, w).Run(context.Background(), "watch the build", steer)
	if last := h.heard[1]; err != nil || r != "Two of five are done." || !strings.Contains(last, "watch the build") || !strings.Contains(last, "how far is it?") {
		t.Errorf("%q %v\n%s", r, err, last)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if _, err := keepAt(&script{says: []string{"ONGOING 600: waiting"}}, w).Run(ctx, "watch", nil); !errors.Is(err, context.Canceled) {
		t.Error("stop did not end the wait:", err)
	}
}

func TestOngoing(t *testing.T) {
	for s, want := range map[string]string{"ONGOING 20: a b": "20s a b", "**ONGOING 5s** - x": "5s x", "ONGOING 99999: y": "1h0m0s y", "The job is ongoing 5 times": "", "Done.": ""} {
		d, n, ok := Ongoing(s)
		if got := d.String() + " " + n; ok != (want != "") || ok && got != want {
			t.Errorf("%q: %q %v", s, got, ok)
		}
	}
}

// The hands check their own work once where something is easily dropped, and what they
// then say counts, whatever its words.
func TestSteady(t *testing.T) {
	long := "go through all of my emails and archive the newsletters but keep the one from Asha and then tell me how many there were and which of them I could unsubscribe from"
	for _, x := range []struct {
		task string
		says []string
		want string
	}{
		{"open Spotify", []string{"Spotify is open."}, "Spotify is open."},
		{"open Spotify", []string{"DONE: Spotify is open."}, "Spotify is open."},
		{long, []string{"Archived two.", "ONGOING 0: two of nine archived"}, "ONGOING 0: two of nine archived"},
		{long, []string{"Archived nine.", "DONE: Archived nine, kept Asha's."}, "Archived nine, kept Asha's."},
		{long, []string{"Which Asha do you mean?"}, "Which Asha do you mean?"},
		{long, []string{"-"}, "-"},
		{Resumed + "\nThe job: x", []string{"I haven't pressed it, since it says Wait.", "ONGOING 5: waiting"}, "ONGOING 5: waiting"},
		{Resumed + "\nThe job: x", []string{"DONE: it is over"}, "it is over"},
	} {
		h := &script{says: x.says}
		r, err := Steady{h}.Run(context.Background(), x.task, nil)
		if err != nil || r != x.want || len(h.says) != 0 {
			t.Errorf("%q -> %q %v, %d left", x.says, r, err, len(h.says))
		}
	}
}

// talk runs a job in which the user says something in each pause.
func talk(t *testing.T, says []string, task string, during ...string) (string, *script, *watched, *Long) {
	t.Helper()
	h, w := &script{says: says}, &watched{block: true}
	l := keepAt(h, w)
	steer := make(chan string)
	go func() {
		for _, s := range during {
			time.Sleep(5 * time.Millisecond)
			steer <- s
		}
	}()
	r, err := l.Run(context.Background(), task, steer)
	if err != nil {
		t.Fatal(err)
	}
	return r, h, w, l
}

// Whatever people say while a job runs, the hands get to judge it, together with the job.
func TestLongSurvivesTalk(t *testing.T) {
	says := []string{"ONGOING 40: entered 1", "What do you mean by from family?", "ONGOING 40: entered 2", "ONGOING 40: entered 3", "ONGOING 40: entered 4", "All entered."}
	r, h, _, _ := talk(t, says, "keep entering the codes until the list is empty", "From family.", "don't ask me anything", "check now", "jetzt nochmal", "use capital letters")
	if r != "All entered." {
		t.Fatal(r)
	}
	last := h.heard[len(h.heard)-1]
	for _, want := range []string{"keep entering the codes", "- don't ask me anything", "The user now says: use capital letters", "entered 4"} {
		if !strings.Contains(last, want) {
			t.Errorf("lost %q:\n%s", want, last)
		}
	}
	if !strings.Contains(h.heard[2], "You had asked them") {
		t.Errorf("the answer came without its question:\n%s", h.heard[2])
	}
}

type busy struct {
	*script
	say func(n int)
}

func (b busy) Run(ctx context.Context, task string, steer <-chan string) (string, error) {
	b.say(len(b.heard))
	return b.script.Run(ctx, task, steer)
}

// Words that no look came for are not lost, even if the hands thought that they were done.
func TestUnheardIsStillDone(t *testing.T) {
	steer := make(chan string)
	h := &script{says: []string{"ONGOING 0: one", "DONE: both", "Three, then."}}
	r, err := keepAt(busy{h, func(n int) {
		if n == 1 {
			steer <- "and a third"
		}
	}}, &watched{}).Run(context.Background(), "do them", steer)
	if err != nil || r != "Three, then." || !strings.Contains(h.heard[2], "The user now says: and a third") {
		t.Errorf("%q %v %q", r, err, h.heard)
	}
}

// A job that was stopped is offered once to the hands, which know whether it is meant.
func TestStoppedJobCanGoOn(t *testing.T) {
	h := &script{says: []string{"ONGOING 40: added eight", "ONGOING 0: going on", "17 in all.", "ok"}}
	l := keepAt(h, &watched{block: true})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	l.Run(ctx, "go on adding jobs", nil)
	if r, err := l.Run(context.Background(), "weiter", nil); r != "17 in all." || err != nil {
		t.Error(r, err)
	}
	for _, q := range h.heard[1:] {
		if !strings.Contains(q, "go on adding jobs") || !strings.Contains(q, "added eight") || !strings.Contains(q, "weiter") {
			t.Errorf("lost the job: %s", q)
		}
	}
	l.Run(context.Background(), "open Spotify", nil)
	if q := h.heard[3]; q != "open Spotify" {
		t.Errorf("a finished job came up again: %s", q)
	}
}

func TestAsidesReachTheModels(t *testing.T) {
	h := &script{says: []string{"ok", "ok"}}
	l := keepAt(h, &watched{})
	l.Aside("close Spotify")
	l.Aside("next song")
	l.Run(context.Background(), "open it again", nil)
	l.Run(context.Background(), "thanks, now the other", nil)
	if !strings.Contains(h.heard[0], "close Spotify; next song") || strings.Contains(h.heard[1], "Spotify") {
		t.Errorf("%q", h.heard)
	}
}

// Words over work in progress do not break it off, unless they may call it off.
func TestOnlyUrgentWordsInterrupt(t *testing.T) {
	for _, x := range []struct {
		says  string
		turns int
		stops bool
	}{{"you can search in Google also", 3, false}, {"why are you waiting", 3, false}, {"continue", 3, false}, {"the king", 3, false}, {"No, not that one", 3, true}, {"don't send it", 3, true}, {"and play some music", 0, true}} {
		steer, w := make(chan string), &watched{turns: x.turns}
		interrupted := false
		h := during(func(inner <-chan string) {
			steer <- x.says
			select {
			case <-inner:
				interrupted = true
			case <-time.After(20 * time.Millisecond):
			}
			w.Unheard() // a look came for it
		})
		if _, err := keepAt(h, w).Run(context.Background(), "x", steer); err != nil || interrupted != x.stops {
			t.Errorf("%q after %d turns: interrupted %v, %v", x.says, x.turns, interrupted, err)
		}
	}
}

type during func(inner <-chan string)

func (during) Warm(context.Context) error { return nil }
func (during) Close()                     {}
func (f during) Run(_ context.Context, _ string, steer <-chan string) (string, error) {
	f(steer)
	return "ok", nil
}

func TestBackoff(t *testing.T) {
	for _, tc := range []struct {
		wait                     time.Duration
		quiet                    int
		wantEarliest, wantLatest time.Duration
	}{
		{5 * time.Second, 0, time.Second, 5 * time.Second},
		{5 * time.Second, 1, 2 * time.Second, 5 * time.Second},
		{5 * time.Second, 2, 4 * time.Second, 5 * time.Second},
		{5 * time.Second, 3, 8 * time.Second, 8 * time.Second},
		{5 * time.Second, 4, 16 * time.Second, 16 * time.Second},
		{5 * time.Second, 8, time.Minute, time.Minute},
		{100 * time.Second, 0, time.Second, 100 * time.Second},
		{100 * time.Second, 1, 2 * time.Second, 100 * time.Second},
		{100 * time.Second, 2, 4 * time.Second, 100 * time.Second},
		{100 * time.Second, 6, time.Minute, 100 * time.Second},
	} {
		e, l := backoff(tc.wait, tc.quiet)
		if e != tc.wantEarliest || l != tc.wantLatest {
			t.Errorf("backoff(%v, %d) = (%v, %v), want (%v, %v)", tc.wait, tc.quiet, e, l, tc.wantEarliest, tc.wantLatest)
		}
	}
}

type passiveWorld struct {
	fakeWorld
	watched
	deeds []string
}

func (w *passiveWorld) Begin()               { w.deeds = nil }
func (w *passiveWorld) Progress() (int, int) { return len(w.deeds), 0 }
func (w *passiveWorld) Deeds() []string      { return w.deeds }
func (w *passiveWorld) Journal() string      { return strings.Join(w.deeds, "\n") }
func (w *passiveWorld) Overheard(s string)   { w.watched.Overheard(s) }
func (w *passiveWorld) Unheard() []string    { return w.watched.Unheard() }
func (w *passiveWorld) Watch(ctx context.Context, a, b time.Duration) (bool, error) {
	return w.watched.Watch(ctx, a, b)
}

func TestPassiveOngoingEscalatesToPlanner(t *testing.T) {
	// Hands reply ONGOING 5 four times without acting while Watch reports screen changes.
	// On the 3rd consecutive passive changed wake, Pair must escalate to planner REVIEW,
	// whose NEXT breaks the passive loop and finishes cleanly (stripping DONE:).
	h := &script{says: []string{
		"ONGOING 5: waiting",
		"ONGOING 5: still waiting",
		"ONGOING 5: still waiting",
		"ONGOING 5: still waiting",
		"DONE: acted and finished",
	}}
	planner := &fakeMind{says: []string{
		"NEXT: the drawing is already there, take a screenshot and act",
		"DONE: acted and finished",
	}}
	w := &passiveWorld{}
	p := NewPair(h, planner, w, io.Discard)
	l := keepAt(p, w)
	got, err := l.Run(context.Background(), "play the game until it ends", nil)
	if err != nil || got != "acted and finished" {
		t.Fatalf("got (%q, %v), want (%q, nil)", got, err, "acted and finished")
	}
	if len(planner.heard) != 2 || !strings.Contains(planner.heard[0], "REVIEW:") {
		t.Fatalf("expected planner REVIEW escalation, got %q", planner.heard)
	}
}
