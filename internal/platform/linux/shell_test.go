//go:build linux

package linux

import "testing"

func TestShellBelow(t *testing.T) {
	const a, b = 136<<8 | 1, 136<<8 | 2
	all := map[int]process{1: {}, 10: {1, 0}, 11: {10, a}, // a terminal, with its shell
		20: {11, a}, 21: {20, a}, // a browser started from that shell, with a helper
		30: {1, 0}, 31: {30, 0}, 32: {31, b}, // an editor with a terminal in it
		40: {1, 0}, 41: {40, 0}}
	for pid, want := range map[int]bool{10: true, 20: false, 30: true, 40: false, 99: false} {
		if got := shellBelow(all, pid); got != want {
			t.Errorf("%d: %v", pid, got)
		}
	}
	if p := parse("31 (a) b (c) S 30 31 31 34818 -1 0"); p != (process{30, b}) {
		t.Error(p)
	}
}
