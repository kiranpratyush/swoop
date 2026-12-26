package speech

import "testing"

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"Okay, can you can you open Spotify?": "open spotify", "Okay, uh expand the VS Code.": "expand the vs code", "Can you scroll down?": "scroll down",
		"Yes, you close all the tabs.": "you close all the tabs", "open cli.go": "open cli.go", "Okay.": "okay", "Please open it now, please": "open it",
		"move this to my uh my workspace": "move this to my workspace",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFiller(t *testing.T) {
	for s, want := range map[string][2]bool{ // not asked, asked
		"Okay.": {true, false}, "Yeah, okay.": {true, false}, "Wow.": {true, true}, "And uh": {true, true}, "Here we go.": {true, true}, "Okay cool": {true, false}, "Go ahead.": {true, false}, "": {true, true},
		"No.": {false, false}, "Continue.": {false, false}, "Okay, close it.": {false, false}, "Stop.": {false, false}, "Down": {false, false}, "undo": {false, false}, "Good, now save": {false, false},
	} {
		if a, b := Filler(s, false), Filler(s, true); a != want[0] || b != want[1] {
			t.Errorf("Filler(%q) = %v, %v", s, a, b)
		}
	}
}
