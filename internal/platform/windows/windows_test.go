//go:build windows

package windows

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swoop/internal/keys"
	"swoop/internal/platform"
	"swoop/internal/ui"
)

type target struct {
	t      *testing.T
	log    string
	origin image.Point // of the inside of the window
}

func (a *target) said() string {
	b, _ := os.ReadFile(a.log)
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func (a *target) until(what string, ok func() bool) {
	a.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	a.t.Fatalf("no %s; the window said:\n%s", what, a.said())
}

func (a *target) hears(s string) {
	a.t.Helper()
	a.until(fmt.Sprintf("%q", s), func() bool { return strings.Contains(a.said(), s) })
}

func start(t *testing.T) *target {
	t.Helper()
	a := &target{t: t, log: filepath.Join(t.TempDir(), "log")}
	os.WriteFile(a.log, nil, 0o600)
	script, _ := filepath.Abs("testdata/app.ps1")
	c := exec.Command("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script, a.log+".out")
	a.log += ".out"
	if err := c.Start(); err != nil { // tethered commands get no window
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	a.hears("ready ")
	fmt.Sscanf(a.said(), "ready %d %d", &a.origin.X, &a.origin.Y)
	return a
}

// TestDesktop does on a real desktop what swoop does there.
func TestDesktop(t *testing.T) {
	sys, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	w := sys.(*Windows)
	ms := sys.Monitors()
	if len(ms) == 0 || ms[0].At.Dx() < 640 {
		t.Fatalf("monitors: %+v", ms)
	}
	t.Logf("monitors: %+v; status %q", ms, sys.Status())
	a := start(t)
	win := func() platform.Window {
		t.Helper()
		ws, err := sys.Windows()
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range ws {
			if x.Title == "swoop target" {
				return x
			}
		}
		t.Fatalf("the window is not among %+v", ws)
		return platform.Window{}
	}
	me := win()
	if me.Class != "powershell" || me.Monitor == "" {
		t.Errorf("%+v", me)
	}
	if err := sys.Focus(me.ID); err != nil {
		t.Fatal(err)
	}
	d, err := sys.Display("")
	if err != nil {
		t.Fatal(err)
	}
	h := platform.NewHands(d)
	sw, sh := d.Size()
	at := func(x, y int) { // inside the window
		t.Helper()
		x, y = x+a.origin.X, y+a.origin.Y
		if err := h.Move(x, y, sw, sh); err != nil {
			t.Fatal(err)
		}
		if cx, cy, ok := sys.Cursor(); !ok || cx != x || cy != y {
			t.Errorf("the pointer is at %d,%d instead of %d,%d", cx, cy, x, y)
		}
	}
	pixel := func(x, y int) color.RGBA {
		t.Helper()
		f, err := d.Grab(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		o := y*f.Stride + x*4
		return color.RGBA{f.Pix[o+2], f.Pix[o+1], f.Pix[o], 255}
	}
	green := color.RGBA{10, 200, 30, 255}
	a.until("green window in a capture", func() bool { return pixel(a.origin.X+400, a.origin.Y+300) == green })
	t0 := time.Now()
	for range 20 {
		d.Grab(context.Background())
	}
	t.Logf("a capture takes %v", time.Since(t0)/20)

	at(100, 70)
	h.Click(keys.Left, 1, 0)
	if err := h.Type(context.Background(), "wrong"); err != nil {
		t.Fatal(err)
	}
	combo := func(s string) {
		t.Helper()
		c, err := keys.ParseCombo(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.Press(context.Background(), c, 0); err != nil {
			t.Fatal(err)
		}
	}
	combo("ctrl+Home") // this kind of text box does not know ctrl+a
	combo("ctrl+shift+End")
	h.Type(context.Background(), "Grüße {x} \U0001F600\nzwei!")
	combo("shift+Home")
	h.Type(context.Background(), "two")
	at(100, 220)
	h.Click(keys.Left, 1, 0)
	a.hears("submit Grüße {x} \U0001F600|two\n")
	at(400, 300)
	h.Click(keys.Right, 1, 0)
	a.hears("down Right 400 300")
	h.Scroll(2, false, 0)
	a.until("two notches down", func() bool { return strings.Count(a.said(), "wheel -120") == 2 })

	// Windows move about.
	for _, x := range []struct {
		op, to string
		ok     func(platform.Window) bool
	}{
		{platform.Resize, "500x300", func(w platform.Window) bool { return w.At.Size() == image.Pt(500, 300) }},
		{platform.Center, "", func(w platform.Window) bool {
			return w.At.Min.X > ms[0].At.Min.X+50 && w.At.Size() == image.Pt(500, 300)
		}},
		{platform.Maximize, "", func(w platform.Window) bool { return w.Full }},
		{platform.Restore, "", func(w platform.Window) bool { return !w.Full && w.At.Size() == image.Pt(500, 300) }},
		{platform.ToMonitor, me.Monitor, func(w platform.Window) bool { return w.Focused && w.Monitor == me.Monitor }},
		{platform.Minimize, "", func(w platform.Window) bool { return w.Minimized }},
	} {
		if err := sys.Arrange(context.Background(), me, x.op, x.to); err != nil {
			t.Errorf("%s: %v", x.op, err)
		}
		a.until(x.op, func() bool { return x.ok(win()) })
	}
	if err := sys.Focus(me.ID); err != nil || win().Minimized || !win().Focused {
		t.Errorf("not back from hiding: %v %+v", err, win())
	}
	if err := sys.Arrange(context.Background(), platform.Window{ID: "0x1"}, platform.Close, ""); err == nil {
		t.Error("closed nothing")
	}

	panel(t, sys, h, a, pixel, me)

	if ps := w.Programs(); len(ps) < 3 {
		t.Errorf("programs: %v", ps)
	} else {
		t.Logf("%d programs, such as %v", len(ps), ps[0])
	}
	if sys.Launch("calc.exe & whoami") == nil || sys.OpenURL("file:///C:/Windows") == nil {
		t.Error("opened what it must not")
	}
	if v, _, err := volume(); err == nil {
		if err := sys.Adjust(context.Background(), "volume", "37%"); err != nil {
			t.Error(err)
		}
		if n, _, _ := volume(); n != 37 {
			t.Errorf("volume %d", n)
		}
		setVolume(v)
	} else {
		t.Logf("volume not tested: %v", err)
	}
	sys.Arrange(context.Background(), me, platform.Close, "")
	a.hears("closed")
}

func panel(t *testing.T, sys platform.Platform, h *platform.Hands, a *target, pixel func(x, y int) color.RGBA, me platform.Window) {
	scr, err := sys.Panel()
	if err != nil {
		t.Fatal(err)
	}
	defer scr.Close()
	clicks := make(chan ui.Button, 8)
	scr.Clicked(func(b ui.Button) { clicks <- b })
	paint := func(w, h int) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(img, img.Rect, image.NewUniform(color.RGBA{200, 0, 0, 255}), image.Point{}, draw.Src)
		return img
	}
	m, _ := find("")
	w, _ := scr.Size("")
	if w == 0 {
		t.Fatal("no size")
	}
	k := m.scale()
	x, y := m.work.Max.X-int(100*k), m.work.Min.Y+int(60*k)
	// Under the panel lies the window, green all over.
	if err := place(func() uintptr { n, _ := handle(me.ID); return n }(), m.work); err != nil {
		t.Fatal(err)
	}
	green := color.RGBA{10, 200, 30, 255}
	a.until("green below the panel", func() bool { return pixel(x, y) == green })
	if err := scr.Panel("", paint(300, 200), false); err != nil {
		t.Fatal(err)
	}
	if err := scr.Button(ui.Mic, "", paint(36, 36), 9, 9, false); err != nil {
		t.Fatal(err)
	}
	for s := range ui.Sides {
		if err := scr.Edge("", s, paint(20, 20)); err != nil {
			t.Error(err)
		}
	}
	if err := scr.Pointer("", paint(20, 20), 0.5, 0.5); err != nil {
		t.Error(err)
	}
	time.Sleep(300 * time.Millisecond)
	if c := pixel(x, y); c != green {
		t.Logf("the panel shows in captures: %v", c)
	}
	sw, sh := h.Size()
	before := strings.Count(a.said(), "down Left")
	h.Move(x-m.at.Min.X, y-m.at.Min.Y, sw, sh)
	h.Click(keys.Left, 1, 0)
	a.until("click through the panel", func() bool { return strings.Count(a.said(), "down Left") == before+1 })
	h.Move(m.work.Max.X-int((14+9+18)*k)-m.at.Min.X, m.work.Min.Y+int((14+9+18)*k)-m.at.Min.Y, sw, sh)
	h.Click(keys.Left, 1, 0)
	select {
	case b := <-clicks:
		if b != ui.Mic {
			t.Error(b)
		}
	case <-time.After(5 * time.Second):
		t.Error("the button was not clicked")
	}
	focused := func() uintptr { f, _, _ := foreground.Call(); return f }
	mine, _ := handle(me.ID)
	if focused() != mine {
		t.Error("the button took the keyboard")
	}

	typed := make(chan ui.Stroke, 64)
	if err := scr.Keyboard(func(s ui.Stroke) { typed <- s }); err != nil {
		t.Fatal(err)
	}
	h.Type(context.Background(), "aé\U0001F600")
	for _, c := range []string{"BackSpace", "ctrl+Left", "ctrl+v", "Return"} {
		combo, _ := keys.ParseCombo(c)
		h.Press(context.Background(), combo, 0)
	}
	got := ""
	for end := time.After(5 * time.Second); !strings.HasSuffix(got, "Return"); {
		select {
		case s := <-typed:
			got += fmt.Sprintf("%s%s", s.Text, s.Name)
			if s.Ctrl {
				got += "^"
			}
			got += " "
			got = strings.TrimSuffix(got, " ") + map[bool]string{true: "", false: " "}[s.Name == "Return"]
		case <-end:
			t.Fatalf("typed %q", got)
		}
	}
	if got != "a é \U0001F600 BackSpace Left^ v^ Return" {
		t.Errorf("typed %q", got)
	}
	if err := scr.Keyboard(nil); err != nil || focused() != mine {
		t.Errorf("the window did not get the keyboard back: %v", err)
	}
	if err := scr.Panel("", nil, false); err != nil {
		t.Error(err)
	}
	scr.Button(ui.Mic, "", nil, 0, 0, false)
}

func TestApps(t *testing.T) {
	if a := parseApps([]byte(`[{"Name":"Paint","AppID":"b!App"},{"Name":"","AppID":"x"},{"Name":"Edge","AppID":"a"}]`)); len(a) != 2 || a[0].Name != "Edge" {
		t.Error(a)
	}
}

// TestShortcuts presses one as a user would.
func TestShortcuts(t *testing.T) {
	sys, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	d, err := sys.Display("")
	if err != nil {
		t.Fatal(err)
	}
	k, _ := keys.ParseCombo("ctrl+alt+f8")
	got := make(chan string, 1)
	ss := []platform.Shortcut{{Word: "mute", Keys: k}}
	failed, release := sys.Shortcuts(ss, func(w string) { got <- w })
	if len(failed) > 0 {
		t.Fatal(failed)
	}
	if again, stop := sys.Shortcuts(ss, func(string) {}); again["mute"] == nil {
		t.Error("the same shortcut twice")
	} else {
		stop()
	}
	d.Hold(k.Mods)
	d.Key(k.Code, true)
	d.Key(k.Code, false)
	d.Hold(0)
	select {
	case w := <-got:
		if w != "mute" {
			t.Error(w)
		}
	case <-time.After(3 * time.Second):
		t.Error("nobody noticed")
	}
	release()
	if failed, release := sys.Shortcuts(ss, func(string) {}); len(failed) > 0 {
		t.Error("not given back:", failed)
	} else {
		release()
	}
}

// TestIdle: working beside the user depends on knowing when they last did something.
func TestIdle(t *testing.T) {
	sys, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	on, err := sys.Display("")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(600 * time.Millisecond)
	before, ok := sys.Idle()
	if !ok {
		t.Fatal("the system does not say")
	}
	for i := range 3 {
		if err := on.Move(100+i*50, 100, 1000, 1000); err != nil {
			t.Fatal(err)
		}
	}
	if after, _ := sys.Idle(); before < 300*time.Millisecond || after > 250*time.Millisecond {
		t.Errorf("idle for %v, and for %v after a movement", before, after)
	}
}
