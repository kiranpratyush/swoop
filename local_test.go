package main

import (
	"image"
	"testing"

	"swoop/internal/apps"
	"swoop/internal/desktop"
	"swoop/internal/platform"
	"swoop/internal/tool"
)

// office is a computer with some windows, on which nothing can be done: that would panic.
type office struct{ platform.Platform }

type pane struct{ platform.Display }

func (pane) Name() string     { return "A" }
func (pane) Size() (int, int) { return 640, 400 }

func (office) Display(string) (platform.Display, error) { return pane{}, nil }
func (office) Ops() []string                            { return nil }
func (office) Tools(func(...string) bool) []tool.Tool   { return nil }
func (office) Programs() []platform.Program {
	return []platform.Program{{ID: "spotify", Name: "Spotify"}}
}
func (office) Monitors() []platform.Monitor {
	return []platform.Monitor{{Name: "A", Focused: true, At: image.Rect(0, 0, 640, 400)}, {Name: "B", At: image.Rect(640, 0, 1280, 400)}}
}
func (office) Windows() ([]platform.Window, error) {
	return []platform.Window{{ID: "1", Class: "firefox", Monitor: "A", Focused: true}, {ID: "2", Class: "foot", Monitor: "A"}, {ID: "3", Class: "foot", Monitor: "A"}}, nil
}

// What needs no model is known as such before the sentence has ended, and nothing is done yet.
func TestLocal(t *testing.T) {
	desk, err := desktop.Open(desktop.Config{MaxLong: 640, Quality: 50}, office{})
	if err != nil {
		t.Fatal(err)
	}
	s := &session{desk: desk}
	for said, want := range map[string]bool{
		"Open Spotify.": true, "focus firefox": true, "close Firefox": true, "move firefox to the other screen": true, "open linkedin dot com": true,
		"maximize Spotify": false, // it has no window
		"close foot":       false, // which one?
		"close it":         false, "open Spotify and play some jazz": false, "open the report": false, "open user.py": false, "write to Ken": false, "open": false,
	} {
		if got := s.local(said, apps.Window{Class: "firefox"}); got != want {
			t.Errorf("%q: %t", said, got)
		}
	}
	if s.dry = true; s.local("open Spotify", apps.Window{}) {
		t.Error("nothing is done at once in a dry run")
	}
}
