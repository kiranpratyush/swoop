package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"swoop/internal/tool"
)

func TestHabits(t *testing.T) {
	past := &history{filepath.Join(t.TempDir(), "swoop", "history.jsonl")}
	h := openHabits(past)
	step := func(s string) []tool.Step { return []tool.Step{{Name: "omarchy", Input: json.RawMessage(s)}} }
	h.learn("Okay, make it cosy.", "code", step(`{"action":"omarchy","command":"theme set gruvbox"}`))
	if h.find("make it cosy", "code") != nil {
		t.Error("trusted after one run")
	}
	h.learn("make it cosy", "code", step(`{"command": "theme set gruvbox", "action":"omarchy"}`))
	h = openHabits(past) // survives a restart
	if !h.knows("Make it cosy.", "code") || h.knows("make it cosy", "spotify") || h.knows("no, make it cosy", "code") || h.last != "" {
		t.Error("does not know what it would do, or did something")
	}
	if len(h.find("Can you make it cosy, please?", "code")) != 1 {
		t.Error("not used after two")
	}
	if h.find("make it cosy", "spotify") != nil || h.find("make it cosier", "code") != nil {
		t.Error("used elsewhere")
	}
	h.find("make it cosy", "code")
	h.find("No, not that.", "code")
	if h.find("make it cosy", "code") != nil {
		t.Error("kept after an objection")
	}
	h.learn("x", "code", step(`{"command":"a"}`))
	h.learn("x", "code", step(`{"command":"b"}`))
	if h.find("x", "code") != nil {
		t.Error("two different ways are no habit")
	}
}
