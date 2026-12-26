package main

import "testing"

func TestSite(t *testing.T) {
	for _, c := range [][3]string{
		{"Okay, open linkedin.com.", "The Open LinkedIn dot com", "https://linkedin.com"},
		{"We open x dot com.", "Open X dot com", "https://x.com"},
		{"can you go to mail dot google dot com please", "", "https://mail.google.com"},
		{"Open wikipedia.in", "", "https://wikipedia.in"},
		{"open linkedin.com", "open linked inn dot com", ""}, // not agreed on
		{"open x.com", "open tax dot com", ""},
		{"open user.py", "", ""},
		{"open main.go", "", ""},
		{"open readme.md", "", ""},
		{"open hacker news dot com", "", ""},
		{"open linkedin.com and find my profile", "", ""},
		{"open Spotify", "", ""},
		{"close linkedin.com", "", ""},
	} {
		if got := site(c[0], c[1]); got != c[2] {
			t.Errorf("%q / %q: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
