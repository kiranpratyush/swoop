package agent

import (
	"slices"
	"testing"

	"swoop/internal/hypr"
)

func TestKnown(t *testing.T) {
	for class, want := range map[string][]string{
		"brave-open.spotify.com__-Default": {"spotify"}, "brave-mail.google.com__-Default": {"mail", "google"},
		"brave-browser": {"brave", "browser"}, "com.mitchellh.ghostty": {"ghostty", "terminal"}, "com.microsoft.VSCode": {"code"}, "foot": {"foot", "terminal"},
	} {
		if got := known(class); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", class, got, want)
		}
	}
}

func TestPickMonitor(t *testing.T) {
	ms := []hypr.Monitor{{ID: 0, Name: "eDP-1"}, {ID: 1, Name: "DP-3"}}
	for _, c := range []struct {
		word string
		on   int
		want string
	}{{"laptop", 0, "eDP-1"}, {"monitor", 0, "DP-3"}, {"other", 0, "DP-3"}, {"other", 1, "eDP-1"}, {"dp-3", 0, "DP-3"}, {"kitchen", 0, ""}} {
		if m, _ := pickMonitor(ms, c.word, c.on); m.Name != c.want {
			t.Errorf("%s from %d: %q", c.word, c.on, m.Name)
		}
	}
	three := append(ms, hypr.Monitor{ID: 2, Name: "DP-4"})
	if _, ok := pickMonitor(three, "other", 0); ok {
		t.Error("guessed between two monitors")
	}
}

func TestState(t *testing.T) {
	if s := volumeText("Volume: 0.30 [MUTED]"); s != "volume 30%, muted" {
		t.Error(s)
	}
	if n, ok := volume("Volume: 0.29"); n != 29 || !ok {
		t.Error(n, ok)
	}
	if volumeText("") != "" || (player{}).String() != "" {
		t.Error("something out of nothing")
	}
	if from(hypr.Window{Tags: []string{"x", "omarchy-minimized-from-13*"}}) != "13" || from(hypr.Window{Tags: []string{"omarchy-minimized-from-x"}}) != "" {
		t.Error("from")
	}
	if a := exactVolume([]string{"theme", "set", "x", "30%"}); a[3] != "30%" {
		t.Error(a)
	}
	for _, bad := range [][]string{{"launch", "terminal", "rm", "--help"}, {"--help", "--help"}, {"theme"}} {
		if describes(bad) {
			t.Errorf("%q", bad)
		}
	}
	if !describes([]string{"theme", "--help"}) {
		t.Error("group help")
	}
}
