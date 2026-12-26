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
		{"undo the last commit", true, ``}, {"save the file as main.go", true, ``}, {"delete line endings", true, ``}, {"", true, ``}, {"up", false, `{"action":"scroll","scroll_amount":6,"scroll_direction":"up"}`},
		{"And do that.", true, `{"name":"undo","op":"command"}`}, {"do that", true, ``},
		// as really said, from the history
		{"Claude go to a new line.", true, `{"name":"line_below","op":"command"}`}, {"Can you scroll down?", true, `{"name":"page_down","op":"command"}`},
		{"Okay, revert it back.", true, `{"name":"undo","op":"command"}`}, {"Okay, line number 54 to 56 commented out.", true, `{"from":54,"op":"select","then":"comment","to":56}`},
		{"Claude format the document.", true, `{"name":"format","op":"command"}`}, {"Okay, minimize file explorer.", true, `{"name":"hide_sidebar","op":"command"}`}, {"Minimize the exposure.", true, `{"name":"hide_sidebar","op":"command"}`}, {"Can minimize the VS Code file explorers.", true, `{"name":"hide_sidebar","op":"command"}`}, {"Minimize the file explorer in VS Code.", true, `{"name":"hide_sidebar","op":"command"}`}, {"Minimize the file explorer", false, ``},
		{"Go to 32.", true, `{"line":32,"op":"goto"}`}, {"Go to 32.", false, ``}, {"Go to workspace 3", true, `{"action":"workspace","to":"3"}`}, {"32", true, ``},
		{"Down a bit.", false, `{"action":"scroll","scroll_amount":3,"scroll_direction":"down"}`}, {"Okay scroll to the down.", false, `{"action":"scroll","scroll_amount":6,"scroll_direction":"down"}`}, {"Down to the end.", false, `{"action":"scroll","scroll_amount":100,"scroll_direction":"down"}`}, {"scroll up a little", false, `{"action":"scroll","scroll_amount":3,"scroll_direction":"up"}`}, {"the end", false, `{"action":"scroll","scroll_amount":100,"scroll_direction":"down"}`},
		{"Okay, can you increase the Omar C volume to thirty percent?", false, `{"action":"omarchy","command":"audio output volume 30%"}`}, {"set the volume to thirty per cent", false, `{"action":"omarchy","command":"audio output volume 30%"}`}, {"Increase my Omar key volume.", false, `{"action":"omarchy","command":"audio output volume raise"}`}, {"brightness to 0", false, `{"action":"omarchy","command":"brightness display 1%"}`}, {"volume 500", false, ``},
		{"pause the music", false, `{"action":"media","op":"pause"}`}, {"next song", true, `{"action":"media","op":"next"}`}, {"play", false, `{"action":"media","op":"play"}`}, {"Click play.", false, `{"action":"media","op":"play"}`}, {"next", false, ``}, {"play it to me again", false, ``}, {"play artists", false, ``}, {"skip this song", false, `{"action":"media","op":"next"}`}, {"Yeah, open file explorers.", true, `{"name":"explorer","op":"command"}`},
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
