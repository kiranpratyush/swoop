//go:build linux

package e2e

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"swoop/internal/voice"
)

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// recording renders lines of speech, each preceded by a pause, as a 16 kHz wav.
func recording(t *testing.T, path string, parts ...any) {
	t.Helper()
	recordingBy(t, voice.ClearID, path, parts...)
}

func recordingBy(t *testing.T, who, path string, parts ...any) {
	t.Helper()
	spk, err := voice.LoadSpeaker(who)
	if err != nil {
		t.Skip(err)
	}
	const rate = 16000
	var out []float32
	for _, p := range parts {
		switch p := p.(type) {
		case time.Duration:
			out = append(out, make([]float32, int(p.Seconds()*rate))...)
		case string:
			in, hz := spk.Synth(p)
			for i := 0; ; i++ {
				j := i * hz / rate
				if j >= len(in) {
					break
				}
				out = append(out, in[j]*0.6)
			}
		}
	}
	pcm := voice.PCM(out)
	h := make([]byte, 44)
	copy(h, "RIFF")
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[40:], uint32(len(pcm)))
	if err := os.WriteFile(path, append(h, pcm...), 0o600); err != nil {
		t.Fatal(err)
	}
}

// realHome gives swoop the user's speech models and Claude sign-in, nothing else.
func (w *world) realHome() {
	w.env = append(w.env, "HOME="+os.Getenv("HOME"), "XDG_CONFIG_HOME="+filepath.Dir(w.log))
}

func (w *world) session(args ...string) (*safeBuffer, io.Writer) {
	c := exec.Command(bin, append([]string{"-triage", w.triage()}, append(w.clis(), args...)...)...)
	c.Env = w.env
	out := &safeBuffer{}
	c.Stdout, c.Stderr = out, out
	in, _ := c.StdinPipe()
	if err := c.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() {
		in.Close()
		c.Process.Signal(os.Interrupt)
		time.AfterFunc(3*time.Second, func() { c.Process.Kill() })
		c.Wait()
		w.t.Logf("session:\n%s", strings.ReplaceAll(out.String(), "\r\033[K", "\n"))
	})
	return out, in
}

func TestSpokenStopReleasesMouse(t *testing.T) {
	w := setup(t, reply{hang: true, calls: []call{
		{name: "mouse_move", input: `{"coordinate":[900,500]}`},
		{name: "left_mouse_down", input: `{}`},
	}})
	w.realHome()
	wav := filepath.Join(filepath.Dir(w.log), "say.wav")
	recording(t, wav, 500*time.Millisecond, "Drag the box to the right.", 2500*time.Millisecond, "Okay, stop!", 2*time.Second)
	out, _ := w.session("-via", "api", "-planner=off", "-mic", wav)
	w.until("press", func() bool { return len(w.events("press")) == 1 })
	w.until("release", func() bool { return len(w.events("release")) == 1 })
	w.until("stopped", func() bool { return strings.Contains(out.String(), "stopped") })
	if n := len(w.requests()); n != 1 {
		t.Errorf("%d requests: the stop word was sent to the model", n)
	}
}

// The live tests spend real usage on the signed-in Claude account.
func live(t *testing.T) *world {
	return liveApp(t, "app.py")
}

// real sends swoop to the real models instead of the scripted one.
func (w *world) real() {
	keep := w.env[:0]
	for _, e := range w.env {
		if !strings.HasPrefix(e, "ANTHROPIC_") {
			keep = append(keep, e)
		}
	}
	w.env = keep
}

func liveApp(t *testing.T, script string) *world {
	if os.Getenv("SWOOP_LIVE") == "" {
		t.Skip("set SWOOP_LIVE=1 to run against the real Claude CLI")
	}
	w := setupApp(t, script)
	w.realHome()
	// Tests must neither read nor add to what the user has asked for.
	w.env = append(w.env, "XDG_STATE_HOME="+filepath.Dir(w.log), "SWOOP_DEBUG="+os.Getenv("SWOOP_DEBUG"))
	w.real()
	if agy, err := exec.LookPath("agy"); err == nil { // it alone may use the session's keyring, to sign in
		sh := fmt.Sprintf("#!/bin/sh\nXDG_RUNTIME_DIR='%s' DBUS_SESSION_BUS_ADDRESS='%s' exec '%s' \"$@\"\n", os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("DBUS_SESSION_BUS_ADDRESS"), agy)
		if err := os.WriteFile(filepath.Dir(w.log)+"/bin/agy", []byte(sh), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { t.Logf("cost:\n%s", w.usage()) })
	return w
}

func (w *world) usage() string {
	c := exec.Command(bin, append(w.clis(), "usage")...)
	c.Env = w.env
	out, _ := c.CombinedOutput()
	return string(out)
}

// TestLiveMeter runs one session of ordinary requests per planner, to see what they cost
// and how long they take: SWOOP_PLANNERS="off claude-haiku-5-5" picks which.
func TestLiveMeter(t *testing.T) {
	asks := []string{
		"Okay, type grocery list in the text field.",
		"now replace that with shopping for Sunday",
		"What is on the screen right now?",
		"Can you submit it?",
		"no, I meant it should say shopping for Monday, do that and send it again",
		"empty the field",
		"write a polite one line reply to Asha saying I will be ten minutes late, but don't send it",
		"looks good, send it",
	}
	for _, planner := range strings.Fields(cmp.Or(os.Getenv("SWOOP_PLANNERS"), "claude-sonnet-5-6 claude-haiku-5-5 off")) {
		t.Run(planner, func(t *testing.T) {
			w := live(t)
			out, in := w.session("-via", "claude", "-voice=false", "-planner", planner, "-advisor", cmp.Or(os.Getenv("SWOOP_ADVISOR"), "claude-opus-5-6"))
			for i, a := range asks {
				io.WriteString(in, a+"\n")
				w.until("the reply to "+a, func() bool { return strings.Count(out.String(), "  done in") > i })
			}
			b, _ := os.ReadFile(filepath.Dir(w.log) + "/swoop/history.jsonl")
			t.Logf("submitted: %v\n%s", w.events("submit"), b)
		})
	}
}

func TestLiveTyped(t *testing.T) {
	w := live(t)
	w.swoop("-via", "claude", "Type Ada Lovelace into the text field, then press the Submit button.")
	if s := w.events("submit"); len(s) != 1 || s[0]["text"] != "Ada Lovelace" {
		t.Errorf("submit events: %v", s)
	}
}

func TestLiveSpoken(t *testing.T) {
	w := live(t)
	wav := filepath.Join(filepath.Dir(w.log), "say.wav")
	recording(t, wav, 1500*time.Millisecond, "Type hello world in the text box and click submit.", 20*time.Second)
	out, _ := w.session("-via", "claude", "-mic", wav, "-trace", w.log+".trace")
	w.until("submit", func() bool { return len(w.events("submit")) > 0 })
	// The synthetic voice is sometimes misheard ("Typologo world"); this is about the pipeline.
	if s, _ := w.events("submit")[0]["text"].(string); !strings.Contains(strings.ToLower(s), "world") {
		t.Errorf("submitted %q", s)
	}
	w.until("reply", func() bool { return strings.Contains(out.String(), "done in") })
}

func TestLiveRedirect(t *testing.T) {
	w := live(t)
	if d := os.Getenv("SWOOP_DEBUG_DIR"); d != "" {
		w.env = append(w.env, "SWOOP_DEBUG="+filepath.Join(d, filepath.Base(filepath.Dir(w.log))))
	}
	out, in := w.session("-via", "claude", "-voice=false")
	io.WriteString(in, "Use the wait action for 8 seconds, then type apple into the text field and click Submit.\n")
	w.until("wait to begin", func() bool {
		return strings.Contains(out.String(), "first token") || len(w.events("press")) > 0 || time.Since(started(w)) > 3*time.Second
	})
	io.WriteString(in, "Don't wait any more, and make it banana instead of apple.\n")
	w.until("submit", func() bool { return len(w.events("submit")) > 0 })
	if s := w.events("submit"); s[0]["text"] != "banana" {
		t.Errorf("submit events: %v", s)
	}
	w.until("reply", func() bool { return strings.Contains(out.String(), "done in") })
}

func started(w *world) time.Time {
	st, err := os.Stat(w.log)
	if err != nil {
		return time.Now()
	}
	return st.ModTime()
}

// A long conversation starts afresh without the user noticing: it still knows what was said.
func TestLiveFreshStart(t *testing.T) {
	w := live(t)
	out, in := w.session("-via", "claude", "-voice=false", "-planner", "off", "-context", "1000")
	io.WriteString(in, "My favourite fruit is the papaya. Just say noted.\n")
	w.until("first reply", func() bool { return strings.Count(out.String(), "done in") == 1 })
	time.Sleep(4 * time.Second) // until the fresh conversation is ready
	io.WriteString(in, "Type my favourite fruit into the text field and click Submit.\n")
	w.until("submit", func() bool { return len(w.events("submit")) > 0 })
	if s, _ := w.events("submit")[0]["text"].(string); !strings.EqualFold(s, "papaya") {
		t.Errorf("submitted %q", s)
	}
	w.until("reply", func() bool { return strings.Count(out.String(), "done in") == 2 })
}

// press clicks as the user does, with a mouse that swoop knows nothing of.
func (w *world) press(x, y int) {
	w.t.Helper()
	sock, _ := filepath.Glob(filepath.Join(filepath.Dir(w.log), "sway-ipc.*.sock"))
	if len(sock) == 0 {
		w.t.Fatal("no way to reach sway")
	}
	b, err := exec.Command("swaymsg", "-s", sock[0], fmt.Sprintf("seat - cursor set %d %d; seat - cursor press button1; seat - cursor release button1", x, y)).CombinedOutput()
	if err != nil {
		w.t.Fatalf("swaymsg: %v %s", err, b)
	}
}

// The microphone on the panel takes clicks; the rest of the panel lets them through.
func TestMuteButton(t *testing.T) {
	click := func(x, y int) reply {
		return reply{calls: []call{{name: "left_click", input: fmt.Sprintf(`{"coordinate":[%d,%d]}`, x, y)}}}
	}
	// The panel is 14 in from the top right corner; the model works at two thirds scale.
	const x, y = 1920 - 14 - 9 - 18, 14 + 9 + 18
	w := setup(t, click(x*2/3, y*2/3), reply{text: "done"})
	w.realHome()
	wav := filepath.Join(filepath.Dir(w.log), "say.wav")
	recording(t, wav, 25*time.Second)
	out, in := w.session("-via", "api", "-planner=off", "-mic", wav)
	w.until("listening", func() bool { return strings.Contains(out.String(), "Listening.") })
	time.Sleep(time.Second) // the button comes up
	for _, want := range []string{"microphone muted", "microphone on"} {
		w.press(x, y)
		w.until(want, func() bool { return strings.Contains(out.String(), want) })
	}
	if n := len(w.events("press")); n != 0 {
		t.Errorf("the app got %d clicks meant for the button", n)
	}
	io.WriteString(in, "press that little thing\n")
	w.until("swoop's own click, which the panel makes way for", func() bool { return len(w.events("press")) == 1 })
	if n := strings.Count(out.String(), "microphone "); n != 2 {
		t.Errorf("toggled %d times", n)
	}
}

// The panel can be typed into: it takes the keyboard, swoop's own typing waits meanwhile,
// and what was typed is a request like any other.
func TestTypeInPanel(t *testing.T) {
	w := setup(t,
		reply{calls: []call{{name: "left_click", input: entry}, {name: "type", input: `{"text":"from swoop"}`}, {name: "left_click", input: submit}}}, reply{text: "written"}, reply{text: "all right"})
	out, in := w.session("-via", "api", "-planner=off", "-voice=false")
	w.until("the start", func() bool { return strings.Contains(out.String(), "swoop: ") })
	time.Sleep(time.Second) // the panel comes up
	w.press(1920-14-9-18, 14+9+18)
	time.Sleep(300 * time.Millisecond)
	press := func(args ...string) {
		c := exec.Command("wtype", args...)
		c.Env = w.env
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatalf("wtype: %v %s", err, b)
		}
	}
	press("fill it én")
	io.WriteString(in, "put your name into the field over there\n") // while the line is still being typed
	w.until("the model's turn", func() bool { return len(w.requests()) == 1 })
	time.Sleep(700 * time.Millisecond)
	if s := out.String(); strings.Contains(s, "written") {
		t.Errorf("swoop typed while the user did:\n%s", s)
	}
	press("-k", "BackSpace", "-k", "Escape")
	w.until("swoop's typing", func() bool { return strings.Contains(out.String(), "written") })
	if s := w.events("submit"); len(s) != 1 || s[0]["text"] != "from swoop" {
		t.Errorf("the field got %v", s)
	}
	c := exec.Command(bin, "type") // what was typed before is still there
	c.Env = w.env
	if b, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	time.Sleep(300 * time.Millisecond)
	press("!", "-k", "Return")
	w.until("the answer", func() bool { return strings.Contains(out.String(), "all right") })
	if !strings.Contains(out.String(), "> fill it é!  (typed)") {
		t.Error(out.String())
	}
}
