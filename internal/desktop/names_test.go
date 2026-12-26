package desktop

import (
	"slices"
	"testing"

	"swoop/internal/platform"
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
	ms := []platform.Monitor{{Name: "eDP-1", Builtin: true}, {Name: "DP-3"}}
	for _, c := range []struct {
		word string
		on   string
		want string
	}{{"laptop", "eDP-1", "eDP-1"}, {"monitor", "eDP-1", "DP-3"}, {"other", "eDP-1", "DP-3"}, {"other", "DP-3", "eDP-1"}, {"dp-3", "eDP-1", "DP-3"}, {"kitchen", "eDP-1", ""}} {
		if m, _ := pickMonitor(ms, c.word, c.on); m.Name != c.want {
			t.Errorf("%s from %s: %q", c.word, c.on, m.Name)
		}
	}
	three := append(ms, platform.Monitor{Name: "DP-4"})
	if _, ok := pickMonitor(three, "other", "eDP-1"); ok {
		t.Error("guessed between two monitors")
	}
}
