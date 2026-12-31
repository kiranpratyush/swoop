//go:build linux

package e2e

import (
	"cmp"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// What is drawn arrives in a program that knows nothing of swoop, as the shapes meant.
func TestDraw(t *testing.T) {
	face := `{"region":[400,100,880,580],"svg":"<svg viewBox='0 0 100 100'><circle cx='50' cy='50' r='50'/><path d='M30 65 Q50 85 70 65'/><line x1='0' y1='0' x2='100' y2='0'/></svg>"}`
	w := setupApp(t, "canvas.py",
		reply{calls: []call{{name: "draw", input: face}}},
		reply{text: "Drawn."})
	w.swoop("draw a face")
	w.until("three lines", func() bool { return len(w.events("line")) == 3 })
	round, straight := 0, 0
	for _, e := range w.events("line") {
		ps := e["points"].([]any)
		far, off, x0, x1 := 0.0, 0.0, math.Inf(1), math.Inf(-1)
		for _, p := range ps {
			x, y := p.([]any)[0].(float64), p.([]any)[1].(float64)
			far = max(far, math.Abs(math.Hypot(x-960, y-510)-359)) // 1.5 times the screenshot's
			off = max(off, math.Abs(y-150))
			x0, x1 = min(x0, x), max(x1, x)
		}
		if far < 5 && len(ps) > 20 {
			round++
		}
		if x1-x0 > 710 && off < 3 {
			straight++
		}
	}
	if round != 1 || straight != 1 {
		t.Errorf("%d circles and %d lines arrived whole", round, straight)
	}
}

// Not a check but a look: SWOOP_LOOK=out.png draws a picture and keeps what it looks like.
func TestLookAtDrawing(t *testing.T) {
	out, pic := os.Getenv("SWOOP_LOOK"), os.Getenv("SWOOP_PICTURE")
	if out == "" {
		t.Skip("SWOOP_LOOK not set")
	}
	w := setupApp(t, "canvas.py",
		reply{calls: []call{{name: "draw", input: `{"region":[240,20,1040,700],"picture":"` + pic + `"}`}}},
		reply{text: "Drawn."})
	w.swoop("draw it")
	c := exec.Command("grim", out)
	c.Env = w.env
	if b, err := c.CombinedOutput(); err != nil {
		t.Error(string(b), err)
	}
}

// TestLiveVisuals asks real models for things to look at, and keeps what came of it in
// SWOOP_LOOK, a folder.
func TestLiveVisuals(t *testing.T) {
	for name, ask := range map[string]string{
		"draw":   "draw a cat in this drawing window",
		"trace":  "draw the Eiffel Tower here, make it look real",
		"trace2": "draw a horse here for my daughter, a realistic one",
		"face":   "draw a portrait of the Mona Lisa here",
		"trace3": "sketch a bicycle here",
	} {
		t.Run(name, func(t *testing.T) {
			w := liveApp(t, "canvas.py")
			out, _ := w.swoop("-via", "claude", "-planner", cmp.Or(os.Getenv("SWOOP_PLANNER"), "off"), "-advisor", "off", ask)
			t.Log(out)
			if look := os.Getenv("SWOOP_LOOK"); look != "" {
				c := exec.Command("grim", filepath.Join(look, name+".png"))
				c.Env = w.env
				c.Run()
				os.WriteFile(filepath.Join(look, name+".txt"), []byte(out), 0o600)
			}
		})
	}
}
