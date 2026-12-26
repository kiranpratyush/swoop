package main

import "testing"

// A model that reads from a script makes the loop testable: no account, no cost, and the
// same every time. swoop's own end-to-end tests work this way too.
func TestLoop(t *testing.T) {
	script := []string{
		`{"actions": [{"tool": "add", "text": "milk"}, {"tool": "tick", "number": 7}, {"tool": "add", "text": "never"}]}`,
		`Sorry! {"actions": [{"tool": "tick", "number": 1}]}`,
		`{"reply": "Done."}`,
	}
	w, n := &world{}, 0
	reply, err := run(w, func(string) (string, error) { n++; return script[n-1], nil }, "buy milk")
	if err != nil || reply != "Done." || w.look() != "1. [x] milk\n" {
		t.Errorf("%q, %v, list:\n%s", reply, err, w.look())
	}
}
