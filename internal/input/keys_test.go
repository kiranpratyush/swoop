package input

import "testing"

func TestParseCombo(t *testing.T) {
	for s, want := range map[string]Combo{
		"Return": {0, 28}, "ctrl+s": {modCtrl, 31}, "ctrl+T": {modCtrl, 20}, "A": {modShift, 30}, "?": {modShift, 53},
		"ctrl+shift+Tab": {modCtrl | modShift, 15}, "super": {modSuper, 125}, "alt+F4": {modAlt, 62}, "ctrl++": {modCtrl, 78},
		"Page_Down": {0, 109}, "super+1": {modSuper, 2},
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
