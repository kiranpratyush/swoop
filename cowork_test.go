package main

import (
	"bufio"
	"io"
	"strings"
	"testing"

	"swoop/internal/platform"
	"swoop/internal/speech"
)

func TestAsksForAScreen(t *testing.T) {
	ms := []platform.Monitor{{Name: "eDP-1", Focused: true}, {Name: "DP-3"}}
	for in, want := range map[string]string{"\n": "DP-3", "1\n": "eDP-1", "0\n": "", "7\n2\n": "DP-3", "x\ny\nz\n": ""} {
		if got := (guide{bufio.NewReader(strings.NewReader(in)), io.Discard}).screen(ms); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestWorkOn(t *testing.T) {
	for s, want := range map[string]string{"Okay, work on the other screen.": "other", "work on the laptop": "laptop", "open Spotify": ""} {
		m := workOn.FindStringSubmatch(speech.Clean(s))
		if want == "" && m != nil || want != "" && (m == nil || m[1] != want) {
			t.Errorf("%q: %q", s, m)
		}
	}
	if !workHere.MatchString(speech.Clean("Stop co-working.")) || !workHere.MatchString(speech.Clean("work where I am please")) {
		t.Error("no way back")
	}
}
