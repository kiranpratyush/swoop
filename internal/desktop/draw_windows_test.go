package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swoop/internal/dirs"
	"swoop/internal/draw"
	"swoop/internal/platform/windows"
	"swoop/internal/studio"
)

func paper(t *testing.T) *Desktop {
	t.Helper()
	sys, err := windows.Open()
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(Config{MaxLong: 1280, Quality: 80}, sys, draw.New(studio.NewFinder(filepath.Join(dirs.State(), "swoop", "pictures"))))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func drawing(t *testing.T, d *Desktop, x0, y0, x1, y1 int, svg string) {
	t.Helper()
	in, _ := json.Marshal(map[string]any{"region": []int{x0, y0, x1, y1}, "svg": svg})
	for _, x := range d.Tools() {
		if x.Name() == "draw" {
			t0 := time.Now()
			r, err := x.Do(context.Background(), in)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s In %v.", r.Text, time.Since(t0))
			return
		}
	}
	t.Fatal("no draw")
}

// What is drawn arrives as the shapes meant.
func TestDrawOnWindows(t *testing.T) {
	d := paper(t)
	log := filepath.Join(t.TempDir(), "log")
	c := exec.Command("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "testdata/canvas.ps1", log)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	said := func(n int) []string {
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			b, _ := os.ReadFile(log)
			if ls := strings.Split(strings.TrimSpace(string(b)), "\n"); strings.Count(string(b), "\n") >= n {
				return ls
			}
		}
		b, _ := os.ReadFile(log)
		t.Fatalf("the window said %q", b)
		return nil
	}
	var ox, oy float64
	fmt.Sscanf(said(1)[0], "ready %f %f", &ox, &oy)
	time.Sleep(300 * time.Millisecond)
	scale := float64(d.view.w) / float64(d.sys.Monitors()[0].At.Dx())
	px := func(v float64) int { return int(v * scale) }
	drawing(t, d, px(ox+100), px(oy+100), px(ox+500), px(oy+500), "<svg viewBox='0 0 100 100'><circle cx='50' cy='50' r='50'/><line x1='0' y1='0' x2='100' y2='0'/></svg>")
	round, straight := 0, 0
	for _, l := range said(3)[1:] {
		var x0, x1, far, off = math.Inf(1), math.Inf(-1), 0.0, 0.0
		ps := strings.Fields(l)[1:]
		for _, p := range ps {
			var x, y float64
			fmt.Sscanf(p, "%f,%f", &x, &y)
			x0, x1 = min(x0, x), max(x1, x)
			far, off = max(far, math.Abs(math.Hypot(x-300, y-300)-200)), max(off, math.Abs(y-100))
		}
		if far < 6 && len(ps) > 20 {
			round++
		}
		if x1-x0 > 385 && off < 4 {
			straight++
		}
	}
	if round != 1 || straight != 1 {
		t.Errorf("%d circles and %d lines arrived whole: %q", round, straight, said(3))
	}
}

// Paint knows nothing of swoop. SWOOP_LOOK keeps a picture of what it shows afterwards.
func TestDrawInPaint(t *testing.T) {
	if _, err := exec.LookPath("mspaint.exe"); err != nil {
		t.Skip("no Paint here")
	}
	d := paper(t)
	c := exec.Command("mspaint.exe")
	if err := c.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	id := ""
	for end := time.Now().Add(20 * time.Second); id == "" && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		ws, _ := d.sys.Windows()
		for _, w := range ws {
			if strings.HasSuffix(w.Title, "- Paint") {
				id = w.ID
			}
		}
	}
	if id == "" {
		t.Fatal("Paint did not come up")
	}
	if err := d.sys.Focus(id); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	dark := func() (n int) {
		f, err := d.eye.Grab(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for y := f.H * 3 / 10; y < f.H*6/10; y++ {
			for x := f.W / 10; x < f.W*4/10; x++ {
				if o := y*f.Stride + x*4; int(f.Pix[o])+int(f.Pix[o+1])+int(f.Pix[o+2]) < 200 {
					n++
				}
			}
		}
		return n
	}
	before := dark()
	drawing(t, d, d.w/10, d.h*3/10, d.w*4/10, d.h*6/10, `<svg viewBox="0 0 120 100"><path d="M20 90 V45 L60 12 L100 45 V90 Z"/><rect x="50" y="60" width="20" height="30"/><rect x="28" y="52" width="14" height="14"/><circle cx="85" cy="60" r="8"/><path d="M0 95 Q30 85 60 95 T120 95"/></svg>`)
	time.Sleep(300 * time.Millisecond)
	if out := os.Getenv("SWOOP_LOOK"); out != "" {
		if v, err := d.Look(context.Background()); err == nil {
			os.WriteFile(out, v.JPEG, 0o644)
		}
	}
	if n := dark() - before; n < 300 {
		t.Errorf("only %d points of the house are on the paper", n)
	}
}
