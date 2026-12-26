//go:build linux

package xkb

import (
	"os"
	"testing"
)

func TestPress(t *testing.T) {
	b, err := os.ReadFile("../us.xkb")
	if err != nil {
		t.Fatal(err)
	}
	l, err := New(b)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if n, s, c := l.Press(30); n != "a" || s != "a" || c {
		t.Error(n, s, c)
	}
	l.Hold(1, 0, 0, 0)
	if _, s, _ := l.Press(30); s != "A" {
		t.Error(s)
	}
	l.Hold(4, 0, 0, 0)
	if n, s, c := l.Press(47); n != "v" || s != "" || !c {
		t.Error(n, s, c)
	}
	l.Hold(0, 0, 0, 0)
	for code, want := range map[uint32]string{28: "Return", 1: "Escape", 14: "BackSpace"} {
		if n, s, _ := l.Press(code); n != want || s != "" {
			t.Errorf("%d: %q %q", code, n, s)
		}
	}
	if _, err := New([]byte("nonsense")); err == nil {
		t.Error("read nonsense")
	}
}
