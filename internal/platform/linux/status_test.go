//go:build linux

package linux

import (
	"testing"

	"swoop/internal/platform/linux/hypr"
)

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
