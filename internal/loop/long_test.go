package loop

import (
	"context"
	"errors"
	"io"
	"strings"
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
	waits [][2]time.Duration
	turns int
	block bool
}

func (*watched) Begin()                 {}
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

func TestLasting(t *testing.T) {
	for s, want := range map[string]bool{"keep checking the build": true, "Tell me when the download is done": true, "play this game until it ends": true, "reply whenever someone writes": true,
		"go through all my emails and archive newsletters": true, "Yeah, let's play with others": true, "continue": true,
		"open Spotify": false, "scroll down": false, "play some music": false, "type hello": false, "which train is best": false, "close the other tabs": false} {
		if lasting.MatchString(s) != want {
			t.Errorf("%q", s)
		}
	}
}

func TestSteady(t *testing.T) {
	for _, x := range []struct {
		task, says string
		ongoing    bool
	}{
		{"keep popping until it is over", "Pop 1 of 8 is done and the button says Wait, so I'm holding off for the next one.", true},
		{Resumed + "\nThe job: x", "I haven't pressed it, since it says Wait.", true},
		{"keep popping until it is over", "The game is over and you won.", false},
		{"open Spotify", "Spotify is open. I'll wait for you to choose.", false},
		{"keep an eye on it", "Which window do you mean?", false},
	} {
		r, err := Steady{&script{says: []string{x.says, x.says}}}.Run(context.Background(), x.task, nil)
		if err != nil || isOngoing(r) != x.ongoing {
			t.Errorf("%q -> %q %v", x.says, r, err)
		}
	}
	h := &script{says: []string{"Archived two.", "ONGOING 0: two of nine archived"}}
	if r, _ := (Steady{h}).Run(context.Background(), "go through all my emails", nil); !isOngoing(r) {
		t.Errorf("not asked whether it is done: %q", r)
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

// What people really say while a job runs: "check now" over and over, half sentences, and
// words that were never said. None of it may end the job or crowd out what it is for.
func TestLongSurvivesTalk(t *testing.T) {
	says := []string{"ONGOING 40: entered 1", "What do you mean by from family?", "ONGOING 40: entered 2", "ONGOING 40: entered 3", "ONGOING 40: entered 4", "ONGOING 40: entered 5", "All entered."}
	r, h, w, _ := talk(t, says, "keep entering the codes until the list is empty", "From family.", "don't ask me anything", "check now", "Okay, check it now.", "Try again.", "use capital letters")
	if r != "All entered." {
		t.Fatal(r)
	}
	last := h.heard[len(h.heard)-1]
	for _, want := range []string{"keep entering the codes", "holds throughout:\n- don't ask me anything", "use capital letters", "entered 5"} {
		if !strings.Contains(last, want) {
			t.Errorf("lost %q:\n%s", want, last)
		}
	}
	if strings.Contains(strings.ToLower(last), "check it now") {
		t.Errorf("nudges fill the note:\n%s", last)
	}
	if !strings.Contains(h.heard[2], "You had asked them") {
		t.Errorf("the answer came without its question:\n%s", h.heard[2])
	}
	if a, b := w.waits[2][1], w.waits[len(w.waits)-1][1]; b >= a {
		t.Errorf("nudged, but no quicker: %v, then %v", a, b)
	}
}

func TestLongEndsWhenItShould(t *testing.T) {
	// The user ends an open job, not the hands.
	r, h, _, l := talk(t, []string{"I added eight.", "Added nine more.", "Stopped, 17 in all."}, "go on adding jobs until I tell you to stop", "that is enough")
	if r != "Added nine more." && r != "Stopped, 17 in all." || len(h.heard) < 2 {
		t.Error(r, len(h.heard))
	}
	// "Continue" afterwards means that job, and not some new one.
	h.says = []string{"Again at it."}
	l.World = &watched{}
	steer := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	l.World = &watched{block: true}
	l.Run(ctx, "Okay, continue.", steer)
	if q := h.heard[len(h.heard)-1]; !strings.HasPrefix(q, Resumed) || !strings.Contains(q, "go on adding jobs") {
		t.Errorf("continue lost the job: %s", q)
	}
	// An ordinary question still ends an ordinary request.
	if r, _, _, _ := talk(t, []string{"Which one?"}, "open the file"); r != "Which one?" {
		t.Error(r)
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

func TestNudge(t *testing.T) {
	for s, want := range map[string]bool{"Check now.": true, "Okay, continue.": true, "Try again now": true, "keep going": true, "Continue doing it.": true, "check it": true,
		"check my mail": false, "try the other one": false, "continue with the second list": false, "do the drawing": false, "yes": false, "no": false, "look at the other window": false} {
		if isNudge(s) != want {
			t.Errorf("%q", s)
		}
	}
}

func TestRemarks(t *testing.T) {
	for s, want := range map[string]bool{"No, this doesn't look good.": true, "It does not look like a rose.": true, "Make it look good.": true, "make it better": true, "Draw it properly": true, "That is wrong": true, "not like that": true, "No, that does not look good. Do it again": true,
		"open Spotify": false, "no": false, "make a new folder": false, "do not disturb": false, "write a letter to Asha": false, "the bad debt report": false} {
		if isRemark(s) != want {
			t.Errorf("%q", s)
		}
	}
	h := &script{says: []string{"Drew a flower.", "Redrew it.", "Third."}}
	l := keepAt(h, &watched{})
	for _, s := range []string{"draw a rose", "No, that does not look good", "still not. make it better"} {
		l.Run(context.Background(), s, nil)
	}
	if !strings.Contains(h.heard[1], `for "draw a rose"`) || !strings.Contains(h.heard[1], "Drew a flower.") {
		t.Error(h.heard[1])
	}
}
