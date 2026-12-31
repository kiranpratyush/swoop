//go:build linux

// Package e2e drives the real swoop binary against a scripted model server and a real
// GTK window, each test in its own headless sway, away from the user's session.
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "swoop-e2e-")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "swoop")
	if out, err := exec.Command("go", "build", "-o", bin, "swoop").CombinedOutput(); err != nil {
		fmt.Println(string(out))
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type call struct {
	name  string
	input string
	delay time.Duration // pause before this block streams
}

type reply struct {
	calls []call
	text  string
	hang  bool          // never finish the stream
	after time.Duration // how long the model thinks first
}

type request struct {
	key      string
	Model    string
	Thinking struct{ Type string }
	Tools    []struct{ Type, Name string }
	Messages []struct {
		Role    string
		Content []struct {
			Type        string
			ID          string
			ToolUseID   string `json:"tool_use_id"`
			ToolsetName string `json:"toolset_name"`
			IsError     bool   `json:"is_error"`
			Text        string
			Content     []struct{ Type, Text string }
		}
	}
}

type world struct {
	t       *testing.T
	env     []string
	log     string
	mu      sync.Mutex
	reqs    []request
	replies []reply
	plans   []reply // what the planner model says, in order
	asked   []request
}

func custom(name string) bool {
	switch name {
	case "focus_window", "launch_app", "open_url", "window", "workspace", "monitor", "media", "omarchy", "ask_planner", "make", "draw", "run":
		return true
	}
	return false
}

func (w *world) serve(rw http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		rw.Header().Set("content-type", "application/json")
		io.WriteString(rw, `{"id":"claude-haiku-5-5","type":"model","display_name":"x","created_at":"2026-01-01T00:00:00Z"}`)
		return
	}
	var q request
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		w.t.Errorf("bad request body: %v", err)
	}
	q.key = r.Header.Get("Authorization") + r.Header.Get("X-Api-Key")
	w.checkHistory(q)
	w.mu.Lock()
	seen, script := &w.reqs, w.replies
	if !strings.Contains(q.Model, "haiku") {
		seen, script = &w.asked, w.plans
	}
	i := len(*seen)
	*seen = append(*seen, q)
	rep := reply{text: "out of script"}
	if i < len(script) {
		rep = script[i]
	}
	w.mu.Unlock()

	rw.Header().Set("content-type", "text/event-stream")
	send := func(typ, body string) {
		fmt.Fprintf(rw, "event: %s\ndata: {\"type\":%q%s}\n\n", typ, typ, body)
		rw.(http.Flusher).Flush()
	}
	time.Sleep(rep.after)
	send("message_start", `,"message":{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
	for n, c := range rep.calls {
		time.Sleep(c.delay)
		ts := `,"toolset_name":"computer"`
		if custom(c.name) || !strings.HasPrefix(q.Model, "claude") {
			ts = ""
		}
		send("content_block_start", fmt.Sprintf(`,"index":%d,"content_block":{"type":"tool_use","id":"toolu_%d_%d","name":%q,"input":{}%s}`, n, i, n, c.name, ts))
		partial, _ := json.Marshal(c.input)
		send("content_block_delta", fmt.Sprintf(`,"index":%d,"delta":{"type":"input_json_delta","partial_json":%s}`, n, partial))
		send("content_block_stop", fmt.Sprintf(`,"index":%d`, n))
	}
	if rep.hang {
		<-r.Context().Done()
		return
	}
	stop := "tool_use"
	if rep.calls == nil {
		stop = "end_turn"
		send("content_block_start", `,"index":0,"content_block":{"type":"text","text":""}`)
		send("content_block_delta", fmt.Sprintf(`,"index":0,"delta":{"type":"text_delta","text":%q}`, rep.text))
		send("content_block_stop", `,"index":0`)
	}
	send("message_delta", fmt.Sprintf(`,"delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":9}`, stop))
	send("message_stop", "")
}

// checkHistory enforces what the real API rejects: unanswered calls and lost toolset names.
func (w *world) checkHistory(q request) {
	for i, m := range q.Messages {
		if m.Role != "assistant" {
			continue
		}
		answers := map[string]string{}
		if i+1 < len(q.Messages) {
			for _, b := range q.Messages[i+1].Content {
				if b.Type == "tool_result" {
					answers[b.ToolUseID] = b.ToolsetName
				}
			}
		}
		for _, b := range m.Content {
			if b.Type != "tool_use" {
				continue
			}
			if ts, ok := answers[b.ID]; !ok || ts != b.ToolsetName {
				w.t.Errorf("tool_use %s (toolset %q) answered=%v with toolset %q", b.ID, b.ToolsetName, ok, ts)
			}
		}
	}
}

func setup(t *testing.T, replies ...reply) *world {
	t.Helper()
	return setupApp(t, "app.py", replies...)
}

func setupApp(t *testing.T, script string, replies ...reply) *world {
	t.Helper()
	t.Parallel()
	for _, b := range []string{"sway", "python3", "wtype"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skipf("%s not installed", b)
		}
	}
	dir, err := os.MkdirTemp("", "swp") // short: unix socket paths are limited to 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	w := &world{t: t, log: filepath.Join(dir, "events"), replies: replies}
	srv := httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(srv.Close)
	conf := filepath.Join(dir, "conf")
	os.WriteFile(conf, []byte("output HEADLESS-1 resolution 1920x1080\ndefault_border none\nxwayland disable\n"), 0o600)
	// Nothing a test does may reach the real desktop: not the user's browser, not their
	// apps or settings, not their history. This holds even with their HOME (realHome).
	os.Mkdir(dir+"/bin", 0o700)
	for _, b := range []string{"xdg-open", "gtk-launch", "omarchy"} {
		if err := os.WriteFile(dir+"/bin/"+b, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w.env = []string{
		"SWOOP_LIVE=" + os.Getenv("SWOOP_LIVE"), "SWOOP_BROWSER=" + dir, "XDG_STATE_HOME=" + dir,
		"PATH=" + dir + "/bin:" + os.Getenv("PATH"), "HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "LANG=C.UTF-8",
		"WLR_BACKENDS=headless", "WLR_RENDERER=pixman", "WLR_LIBINPUT_NO_DEVICES=1",
		"GDK_BACKEND=wayland", "GSK_RENDERER=cairo", "GTK_A11Y=none", "GSETTINGS_BACKEND=memory",
		"ANTHROPIC_BASE_URL=" + srv.URL, "ANTHROPIC_API_KEY=test",
	}
	w.start("sway", "-c", conf)
	sock := ""
	w.until("sway socket", func() bool {
		m, _ := filepath.Glob(filepath.Join(dir, "wayland-?"))
		if len(m) > 0 {
			sock = filepath.Base(m[0])
		}
		return sock != ""
	})
	w.env = append(w.env, "WAYLAND_DISPLAY="+sock)
	if script == "" {
		return w
	}
	app, _ := filepath.Abs("testdata/" + script)
	w.start("python3", "-I", app, w.log)
	w.until("app window", func() bool { return len(w.events("ready")) > 0 })
	if e := w.events("ready")[0]; e["w"] != 1920.0 || e["h"] != 1080.0 {
		t.Fatalf("window is %vx%v, want fullscreen", e["w"], e["h"])
	}
	return w
}

func (w *world) start(name string, args ...string) {
	c := exec.Command(name, args...)
	c.Env = w.env
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := c.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() {
		c.Process.Kill()
		c.Wait()
		if w.t.Failed() {
			w.t.Logf("%s output:\n%s", name, out.String())
		}
	})
}

func (w *world) until(what string, ok func() bool) {
	w.t.Helper()
	limit := 30 * time.Second
	if os.Getenv("SWOOP_LIVE") != "" { // real models can be slow without being wrong
		limit = 45 * time.Second
	}
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	w.t.Fatalf("timed out waiting for %s", what)
}

func (w *world) events(kind string) []map[string]any {
	b, _ := os.ReadFile(w.log)
	var out []map[string]any
	for _, l := range strings.Split(string(b), "\n") {
		var e map[string]any
		if json.Unmarshal([]byte(l), &e) == nil && e["kind"] == kind {
			out = append(out, e)
		}
	}
	return out
}

func (w *world) requests() []request {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]request(nil), w.reqs...)
}

// brain switches the planner on only for tests that script or measure it.
func (w *world) brain() string {
	if w.plans == nil {
		return "off"
	}
	return "claude-sonnet-5-6"
}

// Scripted tests know two models, told apart by name; live ones use swoop's own setup.
func (w *world) triage() string {
	for _, e := range w.env {
		if strings.HasPrefix(e, "ANTHROPIC_BASE_URL=") {
			return "off"
		}
	}
	return "claude-haiku-5-5"
}

// clis are the settings for the agents that a test, or else this computer, has.
func (w *world) clis() (args []string) {
	for _, n := range []string{"claude", "copilot", "agy", "opencode"} {
		at := filepath.Join(filepath.Dir(w.log), "bin", n)
		if _, err := os.Stat(at); err != nil {
			if at, err = exec.LookPath(n); err != nil {
				continue
			}
		}
		args = append(args, "-agent", n+"="+at)
	}
	return args
}

func (w *world) swoop(args ...string) (string, []map[string]float64) {
	w.t.Helper()
	trace := w.log + ".trace"
	c := exec.Command(bin, append([]string{"-trace", trace, "-planner", w.brain(), "-triage", w.triage()}, append(w.clis(), args...)...)...)
	c.Env = w.env
	out, err := c.CombinedOutput()
	w.t.Logf("swoop:\n%s", out)
	if err != nil {
		w.t.Fatalf("swoop failed: %v", err)
	}
	var turns []map[string]float64
	b, _ := os.ReadFile(trace)
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]float64
		if json.Unmarshal([]byte(l), &m) == nil {
			turns = append(turns, m)
		}
	}
	return string(out), turns
}

// Screenshot coordinates are 1280x720 for the 1920x1080 output.
const (
	entry  = `{"coordinate":[333,220]}`
	submit = `{"coordinate":[267,353]}`
)

func TestFormFill(t *testing.T) {
	w := setup(t,
		reply{calls: []call{
			{name: "left_click", input: entry},
			{name: "type", input: `{"text":"wrong"}`, delay: 150 * time.Millisecond},
			{name: "key", input: `{"text":"ctrl+a"}`, delay: 150 * time.Millisecond},
			{name: "type", input: `{"text":"Hello, World! {42} ~/a_b"}`, delay: 150 * time.Millisecond},
			{name: "left_click", input: submit, delay: 150 * time.Millisecond},
		}},
		reply{text: "Submitted."})
	out, turns := w.swoop("fill the form")
	if !strings.Contains(out, "Submitted.") {
		t.Error("final reply not printed")
	}
	s := w.events("submit")
	if len(s) != 1 || s[0]["text"] != "Hello, World! {42} ~/a_b" {
		t.Fatalf("submit events: %v", s)
	}
	p := w.events("press")
	if len(p) != 2 || math.Abs(p[0]["x"].(float64)-500) > 1 || math.Abs(p[0]["y"].(float64)-331) > 1 {
		t.Errorf("click missed (500,331): %v", p)
	}
	// The point of the design: acting while the model is still talking.
	if fa, model := turns[0]["first_action_ms"], turns[0]["model_ms"]; fa > model-400 {
		t.Errorf("first action at %.0fms of a %.0fms stream: not overlapping", fa, model)
	}
	q := w.requests()
	last := q[1].Messages[len(q[1].Messages)-1].Content
	res := last[len(last)-1].Content
	if res[len(res)-1].Type != "image" {
		t.Error("no screenshot attached to the last result")
	}
}

func TestFailedActionHaltsBatch(t *testing.T) {
	w := setup(t,
		reply{calls: []call{
			{name: "left_click", input: entry},
			{name: "left_click", input: `{"coordinate":[5000,10]}`},
			{name: "left_click", input: submit},
		}},
		reply{text: "ok"})
	w.swoop("x")
	if n := len(w.events("submit")); n != 0 {
		t.Errorf("action after a failure still ran %d times", n)
	}
	q := w.requests()
	r := q[1].Messages[2].Content
	if r[0].IsError || !r[1].IsError || !r[2].IsError {
		t.Errorf("wrong error flags: %+v", r)
	}
	if got := r[2].Content[0].Text; got != "Not executed: an earlier computer action in this turn failed." {
		t.Errorf("halt text %q", got)
	}
}

func TestDragScrollUnicode(t *testing.T) {
	w := setup(t,
		reply{calls: []call{
			{name: "scroll", input: `{"coordinate":[900,500],"scroll_direction":"down","scroll_amount":3}`},
			{name: "double_click", input: `{"coordinate":[900,500]}`},
			{name: "left_click_drag", input: `{"start_coordinate":[800,600],"coordinate":[1000,650]}`},
			{name: "left_click", input: entry},
			{name: "type", input: `{"text":"naïve ☕"}`},
			{name: "left_click", input: submit},
			{name: "zoom", input: `{"region":[200,200,500,300]}`},
		}},
		reply{text: "ok"})
	w.swoop("x")
	dy := 0.0
	for _, e := range w.events("scroll") {
		dy += e["dy"].(float64)
	}
	if dy != 3 {
		t.Errorf("scrolled %v notches, want 3", dy)
	}
	double := false
	for _, e := range w.events("press") {
		double = double || e["n"] == 2.0
	}
	if !double {
		t.Error("double click not recognised")
	}
	if s := w.events("submit"); len(s) != 1 || s[0]["text"] != "naïve ☕" {
		t.Errorf("submit events: %v", s)
	}
}

func TestStopMidDragThenContinue(t *testing.T) {
	w := setup(t,
		reply{hang: true, calls: []call{
			{name: "mouse_move", input: `{"coordinate":[900,500]}`},
			{name: "left_mouse_down", input: `{}`},
		}},
		reply{text: "second task done"})
	c := exec.Command(bin, "-voice=false", "-planner=off")
	c.Env = w.env
	in, _ := c.StdinPipe()
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Process.Kill()
	io.WriteString(in, "first\n")
	w.until("button press", func() bool { return len(w.events("press")) == 1 })
	t0 := time.Now()
	stop := exec.Command(bin, "stop")
	stop.Env = w.env
	if b, err := stop.CombinedOutput(); err != nil {
		t.Fatalf("swoop stop: %v %s", err, b)
	}
	w.until("button release", func() bool { return len(w.events("release")) == 1 })
	t.Logf("stop to release: %v", time.Since(t0))
	io.WriteString(in, "second\n")
	w.until("second request", func() bool { return len(w.requests()) == 2 })
	in.Close()
	c.Wait()
	if s := out.String(); !strings.Contains(s, "stopped") || !strings.Contains(s, "second task done") {
		t.Errorf("output:\n%s", s)
	}
}
