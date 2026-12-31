//go:build linux

package e2e

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveHear has a model listen for itself. SWOOP_PLANNER may name a planner.
func TestLiveHear(t *testing.T) {
	w := live(t)
	wav := filepath.Join(filepath.Dir(w.log), "say.wav")
	// The pause is long enough to end the sentence: the rest has to interrupt the first part.
	recording(t, wav, 1500*time.Millisecond, "Type hello world in the text box.", 700*time.Millisecond, "And then click submit.", 40*time.Second)
	model := cmp.Or(os.Getenv("SWOOP_MODEL"), "gemini-helium-low")
	out, _ := w.session("-hear="+cmp.Or(os.Getenv("SWOOP_HEAR"), "true"), "-executor", model, "-planner", cmp.Or(os.Getenv("SWOOP_PLANNER"), "off"), "-triage=off", "-advisor=off", "-mic", wav)
	w.until("submit", func() bool { return len(w.events("submit")) > 0 })
	w.until("reply", func() bool { return strings.Contains(out.String(), "done in") })
	b, _ := os.ReadFile(filepath.Dir(w.log) + "/swoop/history.jsonl")
	t.Logf("%s\n%s", out.String(), b)
	if s := w.events("submit"); len(s) != 1 || !strings.Contains(strings.ToLower(s[0]["text"].(string)), "world") {
		t.Errorf("submitted %v", s)
	}
}
