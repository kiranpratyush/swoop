package keys

import "testing"

func TestParseCombo(t *testing.T) {
	for s, want := range map[string]Combo{
		"Return": {0, 28}, "ctrl+s": {Ctrl, 31}, "ctrl+T": {Ctrl, 20}, "A": {Shift, 30}, "?": {Shift, 53},
		"ctrl+shift+Tab": {Ctrl | Shift, 15}, "super": {Super, 125}, "alt+F4": {Alt, 62}, "ctrl++": {Ctrl, 78},
		"Page_Down": {0, 109}, "super+1": {Super, 2},
	} {
		if got, err := ParseCombo(s); err != nil || got != want {
			t.Errorf("%q: got %+v, %v; want %+v", s, got, err, want)
		}
	}
	for _, s := range []string{"bogus", "foo+a", "é"} {
		if _, err := ParseCombo(s); err == nil {
			t.Errorf("%q should fail", s)
		}
	}
}

func TestBrowserKeyNames(t *testing.T) { // models use them for both
	for a, b := range map[string]string{"ArrowDown": "Down", "ctrl+ArrowLeft": "ctrl+Left"} {
		x, err := ParseCombo(a)
		if y, _ := ParseCombo(b); err != nil || x != y {
			t.Errorf("%s: %v %v", a, x, err)
		}
	}
}
