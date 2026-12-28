package model

import (
	"strings"
	"testing"
	"time"
)

func TestGist(t *testing.T) {
	for q, want := range map[string]string{
		"NEW: draw a horse\n(The other recogniser heard: \"a house\")\n\nWindows":                                "NEW: draw a horse",
		"(Since you were last asked, this was done without you:\n\"open mail\" -> Done.)\n\nNEW: reply to Ken\n": "NEW: reply to Ken",
		"The user asked: book a train\n\nSTUCK: what the hands did so far:\nleft_click":                          "book a train: STUCK: what the hands did so far:",
		"what is it": "what is it",
	} {
		if got := gist(q); got != want {
			t.Errorf("%q: %q, want %q", q, got, want)
		}
	}
}

// A planner whose conversation is overlong goes on with it until a fresh process is ready,
// which then knows what was said.
func TestMindTakesOver(t *testing.T) {
	fake(t, "agy")
	made, err := NewCLIMind("gemini-helium-low", "", "You plan.")
	if err != nil {
		t.Fatal(err)
	}
	m := made.(*cliMind)
	defer m.Close()
	ask := func(q, n string) {
		t.Helper()
		if got, err := m.Ask(t.Context(), q, nil); err != nil || !strings.HasPrefix(got, n+" ") {
			t.Errorf("%q %v, want answer %s", got, err, n)
		}
	}
	ask("NEW: draw a horse", "1")
	old := m.proc
	m.mu.Lock()
	m.size = tooSeen
	m.mu.Unlock()
	if m.Rest(); m.spare != nil {
		t.Error("starts another though there is room")
	}
	m.mu.Lock()
	m.size = tooSeen + 1 // too long for Gemini, not for others
	m.mu.Unlock()
	m.Rest()
	spare := m.spare
	if spare == nil || m.proc != old {
		t.Fatal("no other gets ready beside it")
	}
	if m.Rest(); m.spare != spare {
		t.Error("starts one more")
	}
	for end := time.Now().Add(5 * time.Second); !spare.warm() && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	ask("NEW: and a cow", "1") // its first message
	if m.proc != spare || m.spare != nil {
		t.Error("it did not take over")
	}
	// One that is lost is replaced by the one that is ready, too.
	m.mu.Lock()
	m.size = tooSeen + 1
	m.mu.Unlock()
	m.Rest()
	spare = m.spare
	m.drop(m.proc)
	if p, err := m.running(); err != nil || p != spare {
		t.Errorf("started a third (%v)", err)
	}
	m.mu.Lock()
	m.size = tooSeen + 1
	m.mu.Unlock()
	m.Close()
	if m.Rest(); m.spare != nil {
		t.Error("starts one after the end")
	}
}
