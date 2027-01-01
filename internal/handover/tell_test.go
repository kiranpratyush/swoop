package handover

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What the user adds reaches an agent at work, whichever way it takes that, in their own words.
func TestTell(t *testing.T) {
	p := fake(t, everyone...)
	came := make(chan Job, 4)
	p.Done = func(j Job) { came <- j }
	for _, name := range everyone {
		dir := folder(t)
		p.Heard("have it look into the shop")
		if _, err := use(p, input{Agent: name, Task: "patient", Folder: dir}); err != nil {
			t.Fatal(name, err)
		}
		for i := 0; ; i++ {
			if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil && strings.Contains(strings.ToLower(p.Now()), "look") {
				break
			} else if i > 300 {
				t.Fatalf("%s: it does not show what it does: %q", name, p.Now())
			}
			time.Sleep(10 * time.Millisecond)
		}
		p.Heard("tell it to skip   the tests")
		s, err := use(p, input{Op: "tell"})
		if err != nil || !strings.Contains(s, `"tell it to skip the tests"`) {
			t.Fatal(name, s, err)
		}
		os.WriteFile(filepath.Join(dir, "go"), nil, 0o600)
		select {
		case j := <-came:
			if j.Err != nil || !strings.Contains(j.Reply, "heard While you were at it") || !strings.Contains(j.Reply, "skip the tests") || strings.Contains(j.Reply, "first answer") {
				t.Errorf("%s: %q %v", name, j.Reply, j.Err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal(name, "does not end")
		}
		if _, err := use(p, input{Op: "tell"}); err == nil {
			t.Error("told after the end")
		}
		if p.Now() != "" {
			t.Error("still at it:", p.Now())
		}
	}
}

func TestShort(t *testing.T) {
	for in, want := range map[string]string{
		"Viewing /home/me/shop/BE/Order.json":       "Viewing Order.json",
		`Read C:\Users\me\x.go`:                     "Read x.go",
		"Find Step Functions and/or states\n\u202e": "Find Step Functions and/or states",
		"Finding files matching **/*.go":            "Finding files matching **/*.go",
	} {
		if got := short(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if since(44*time.Second) != "40 s" || since(150*time.Second) != "2 min" {
		t.Error(since(44*time.Second), since(150*time.Second))
	}
}
