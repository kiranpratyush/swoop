package model

import "testing"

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
