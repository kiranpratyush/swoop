package model

import (
	"slices"
	"testing"
	"time"
)

func TestScannerAnyChunking(t *testing.T) {
	const in = `{"actions": [{"action":"type","text":"a } ] \" { b"}, {"action":"left_click","coordinate":[1,2]},{"action":"key","text":"\\"}]}`
	for size := 1; size <= len(in); size++ {
		s, got := &scanner{}, []string{}
		for i := 0; i < len(in); i += size {
			for _, o := range s.feed(in[i:min(i+size, len(in))]) {
				got = append(got, string(o))
			}
		}
		if len(got) != 3 || got[0] != `{"action":"type","text":"a } ] \" { b"}` || got[1] != `{"action":"left_click","coordinate":[1,2]}` || got[2] != `{"action":"key","text":"\\"}` {
			t.Fatalf("chunk size %d: %q", size, got)
		}
	}
}

func TestSaysThatItIsWriting(t *testing.T) {
	t0 := time.Now()
	w := writing{since: t0}
	var told []int
	for tenth := range 45 {
		if w.due(t0.Add(time.Duration(tenth) * 100 * time.Millisecond)) {
			told = append(told, tenth)
		}
	}
	if !slices.Equal(told, []int{20, 30, 40}) {
		t.Errorf("told after %v tenths of a second", told)
	}
}
