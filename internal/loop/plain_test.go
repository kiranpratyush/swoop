package loop

import "testing"

func TestPlain(t *testing.T) {
	for s, want := range map[string]bool{
		"Open Spotify.": true, "please open user service and go to line five": true, "Rename max retries to retry limit": true, "Scroll down a bit": true,
		"Create a file called binary tree dot java": true, "Turn off the wifi": true, "can you open the terminal": true, "Okay, can you can you open Spotify?": true, "Okay, uh expand the VS Code.": true, "Okay, move this to my uh my the current workspace in my monitor.": true,
		"change soup deb underscore debug to soup underscore release": true, "Can you please?": false, "Okay. So how was it opened?": false, "Now close all the search tabs": false,
		"Open the best one": false, "Book the train": false, "Which train is fastest": false, "Fix this error": false, "Fill in the form": false, "Add tests for everything": false,
		"Open it and then compare the prices": false, "Play what I like": false, "trains to Bhubaneswar tomorrow": false, "Send it": false, "": false,
		"create a class for a cache with a time limit and least recently used eviction": false, "delete my old drafts": false,
	} {
		if Plain(s) != want {
			t.Errorf("Plain(%q) = %v", s, !want)
		}
	}
}
