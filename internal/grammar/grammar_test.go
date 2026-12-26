package grammar

import (
	"encoding/json"
	"testing"
)

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		said   string
		editor bool
		want   string
	}{
		{"Go to line forty-two.", true, `{"line":42,"op":"goto"}`},
		{"line 1,205", true, ``}, // a comma in a number is the model's business
		{"Go to line one hundred and five", true, `{"line":105,"op":"goto"}`},
		{"go to line two thousand three hundred twelve", true, `{"line":2312,"op":"goto"}`},
		{"Delete lines ten to fifteen.", true, `{"from":10,"op":"edit","text":"","to":15}`},
		{"delete lines 15 to 10", true, ``},
		{"Select line 7", true, `{"from":7,"op":"select","to":7}`},
		{"Undo that, please.", true, `{"name":"undo","op":"command"}`},
		{"down five", true, `{"count":5,"name":"down","op":"command"}`},
		{"move right three words", true, `{"count":3,"name":"word_right","op":"command"}`},
		{"Run it.", true, `{"op":"confirm"}`},
		{"Scroll down", false, `{"action":"scroll","scroll_amount":6,"scroll_direction":"down"}`},
		{"Scroll down", true, `{"name":"page_down","op":"command"}`},
		{"move this window to the other screen", false, `{"action":"window","op":"to_monitor","to":"other"}`},
		{"switch to workspace three", false, `{"action":"workspace","to":"3"}`},
		{"undo", false, ``}, {"go to line 4", false, ``},
		{"undo the last commit", true, ``}, {"save the file as main.go", true, ``}, {"delete line endings", true, ``}, {"", true, ``}, {"up", false, ``},
		{"And do that.", true, `{"name":"undo","op":"command"}`}, {"do that", true, ``},
		// as really said, from the history
		{"Claude go to a new line.", true, `{"name":"line_below","op":"command"}`}, {"Can you scroll down?", true, `{"name":"page_down","op":"command"}`},
		{"Okay, revert it back.", true, `{"name":"undo","op":"command"}`}, {"Okay, line number 54 to 56 commented out.", true, `{"from":54,"op":"select","then":"comment","to":56}`},
		{"Claude format the document.", true, `{"name":"format","op":"command"}`}, {"Okay, minimize file explorer.", true, `{"name":"sidebar","op":"command"}`}, {"Yeah, open file explorers.", true, `{"name":"explorer","op":"command"}`},
		{"comment out lines five to nine", true, `{"from":5,"op":"select","then":"comment","to":9}`}, {"okay", true, ``}, {"Claude open the Claude", true, ``}, {"yes run it", true, `{"op":"confirm"}`},
		{"copy the function above", true, ``}, {"scroll down to the comments", false, ``},
	} {
		got := ""
		if cmd, ok := Match(c.said, c.editor); ok {
			v := cmd.Code
			if v == nil {
				v = cmd.Input
			}
			b, _ := json.Marshal(v)
			got = string(b)
		}
		if got != c.want {
			t.Errorf("%q (editor %v): got %s, want %s", c.said, c.editor, got, c.want)
		}
	}
}

func TestWhole(t *testing.T) {
	for s, want := range map[string]bool{"Undo that.": true, "Format the document.": true, "new line": false, "new line above": true, "save": false, "go to line": false, "delete line": false, "select all": true, "": false, "fix the build": false} {
		if Whole(s, true) != want {
			t.Errorf("Whole(%q) = %v", s, !want)
		}
	}
}
