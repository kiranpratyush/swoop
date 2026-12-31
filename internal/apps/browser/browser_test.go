package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"swoop/internal/apps"
	"swoop/internal/proc"
)

const form = `<!doctype html><title>Apply</title><h1>Application</h1>
<form id=f onsubmit="event.preventDefault();document.getElementById('out').textContent='SENT '+JSON.stringify(Object.fromEntries(new FormData(this)))">
<label>Full name <input name=name required></label>
<label for=em>Email</label><input id=em name=email type=email required>
<label>Born <input type=date name=born></label>
<label>Country <select name=country><option value="">Choose</option><option value=IN>India</option><option value=JP>Japan</option></select></label>
<fieldset><legend>Plan</legend><label><input type=radio name=plan value=free>Free</label><label><input type=radio name=plan value=pro>Pro</label></fieldset>
<label><input type=checkbox name=terms style="opacity:0;position:absolute"><span>I agree</span></label>
<label>Notes <textarea name=notes></textarea></label>
<div>City <input name=city role=combobox aria-label=City autocomplete=off oninput="sug(this)"><div id=s></div></div>
<label>Password <input type=password name=pw id=pw value=hunter2secret></label><button type=button onclick="pw.type='text'">Show password</button>
<label>Card number <input name=cardNumber value="4111111111111111"></label>
<div style="height:3000px"></div><label>Far below <input name=far></label>
<button>Send</button></form><p id=out></p><a href=/next>Next page</a>
<script>function sug(i){s.innerHTML='';if(i.value)for(const c of ['Bengaluru','Bhubaneswar'])if(c.toLowerCase().startsWith(i.value.toLowerCase())){const d=document.createElement('div');d.role='option';d.textContent=c;d.onclick=()=>{i.value=c;s.innerHTML=''};s.append(d)}}</script>`

func open(t *testing.T) (*Browser, string) {
	bin := ""
	for _, b := range []string{"brave", "chromium", "google-chrome-stable"} {
		if p, err := exec.LookPath(b); err == nil {
			bin = p
			break
		}
	}
	if bin == "" {
		t.Skip("no Chromium browser")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/html")
		if r.URL.Path == "/next" {
			time.Sleep(200 * time.Millisecond)
			fmt.Fprint(w, "<title>Second</title><p>You made it to the second page.</p><button onclick=\"alert('Sure?')\">Alert</button>")
			return
		}
		switch r.URL.Path {
		case "/asleep":
			fmt.Fprint(w, "<title>Asleep</title><p>Nobody has looked at this for a while.</p>")
		case "/guarded":
			fmt.Fprint(w, "<title>Guarded</title><p>This page asks before it closes.</p><input><script>onbeforeunload=e=>{e.preventDefault();return 'x'}</script>")
		case "/busy":
			fmt.Fprint(w, "<title>Busy</title><p>This page is always working.</p><script>setInterval(()=>{for(const t=Date.now();Date.now()-t<900;);},901)</script>")
		case "/pictures":
			fmt.Fprint(w, `<title>Pictures</title><p>Two of them.</p><img src=/dot.png width=300 height=200 alt="A red square"><img src=/dot.png width=300 height=200><img src=/dot.png?small width=20 height=20><img src=/dot.png?gone width=200 height=200 style="display:none">`)
		case "/dot.png":
			w.Header().Set("content-type", "image/png")
			m := image.NewRGBA(image.Rect(0, 0, 300, 200))
			draw.Draw(m, m.Bounds(), image.NewUniform(color.RGBA{200, 0, 0, 255}), image.Point{}, draw.Src)
			png.Encode(w, m)
		case "/bare":
			fmt.Fprint(w, `<title>Bare</title><p>A card in plain sight.</p><img src=/dot.png width=300 height=200><input autocomplete="cc-number" value="4111 1111 1111 1111">`)
		case "/last":
			fmt.Fprint(w, "<title>Last</title><p>The last one that was opened.</p>")
		case "/canvas":
			fmt.Fprint(w, `<title>Canvas</title><p>Draw and guess here.</p><canvas width=500 height=360 style="width:500px;height:360px;display:block"></canvas>
<form id=f onsubmit="event.preventDefault();out.textContent+=i.value+';';i.value=''"><input id=i placeholder="Type here"></form><p id=out></p>`)
		default:
			fmt.Fprint(w, form)
		}
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	args := []string{"--headless=new", "--remote-debugging-port=0", "--user-data-dir=" + dir, "--no-first-run", "--disable-gpu", "--window-size=1200,800", srv.URL}
	if os.Getenv("CI") != "" { // machines that build do not let Chrome set up its sandbox
		args = append([]string{"--no-sandbox"}, args...)
	}
	c := exec.Command(bin, args...)
	said, _ := os.Create(filepath.Join(t.TempDir(), "said"))
	defer said.Close()
	c.Stderr = said
	c.Env = append(os.Environ(), "HOME="+dir)
	if err := proc.Tether(c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { proc.Kill(c); c.Wait(); time.Sleep(100 * time.Millisecond) })
	t.Setenv("SWOOP_BROWSER", dir)
	b := New()
	t.Cleanup(b.Close)
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "DevToolsActivePort")); err == nil {
			b.Warm()
			if strings.Contains(b.Describe(context.Background(), apps.Window{Class: "brave-browser"}), "Application") {
				return b, srv.URL
			}
		}
	}
	log, _ := os.ReadFile(said.Name())
	t.Fatalf("the browser did not come up: %.2000s", log)
	return nil, ""
}

// Acting on a page the user is not looking at would be acting blind.
func TestOnlyTheFocusedPage(t *testing.T) {
	b, _ := open(t)
	ctx := context.Background()
	b.tab = ""
	for _, w := range []apps.Window{{}, {Class: "spotify"}, {Class: "brave-browser", Title: "Some other window - Brave"}} {
		if s := b.Describe(ctx, w); s != "" {
			t.Errorf("%+v showed a page: %.80q", w, s)
		}
		for _, op := range []string{`{"op":"click","ref":1}`, `{"op":"back"}`, `{"op":"fill","fields":[{"ref":1,"value":"x"}]}`, `{"op":"read"}`} {
			if _, err := b.Do(ctx, json.RawMessage(op)); err == nil {
				t.Errorf("%+v: %s went ahead", w, op)
			}
		}
	}
	if b.Describe(ctx, apps.Window{Class: "brave-browser", Title: "Apply - Brave"}) == "" {
		t.Error("the focused page was not shown")
	}
	b.Describe(ctx, apps.Window{Class: "brave-browser", Title: "Some other window - Brave"})
	if _, err := b.Do(ctx, json.RawMessage(`{"op":"click","ref":1}`)); err == nil {
		t.Error("acted on a page that lost focus")
	}
}

func TestForm(t *testing.T) {
	b, _ := open(t)
	ctx := context.Background()
	see := func() string { return b.Describe(ctx, apps.Window{Class: "brave-browser", Title: "Apply - Brave"}) }
	do := func(in any) (string, error) {
		t.Helper()
		raw, _ := json.Marshal(in)
		t0 := time.Now()
		s, err := b.Do(ctx, raw)
		t.Logf("%5dms %.140s -> %.300s %v", time.Since(t0).Milliseconds(), raw, s, err)
		return s, err
	}
	t0 := time.Now()
	page := see()
	t.Logf("outline in %v:\n%s", time.Since(t0), page)
	ref := func(label string) int {
		t.Helper()
		m := regexp.MustCompile(`\[(\d+)\] [^\n]*"` + label + `"`).FindStringSubmatch(see())
		if m == nil {
			t.Fatalf("no %q on the page", label)
		}
		n := 0
		fmt.Sscan(m[1], &n)
		return n
	}
	for _, s := range []string{"hunter2", "4111"} {
		if strings.Contains(page, s) {
			t.Errorf("leaked %q", s)
		}
	}
	type field struct {
		Ref   int    `json:"ref"`
		Value string `json:"value"`
	}
	t0 = time.Now()
	r, err := do(map[string]any{"op": "fill", "fields": []field{{ref("Full name"), "Ada Lovelace"}, {ref("Email"), "ada@example.com"}, {ref("Born"), "1815-12-10"},
		{ref("Country"), "japan"}, {ref("Pro"), "true"}, {ref("I agree"), "yes"}, {ref("Notes"), "Line one\nline two ☕"}, {ref("City"), "Bhu"}, {ref("Far below"), "deep"},
		{ref("Password"), "x"}, {ref("Card number"), "1"}}})
	t.Logf("filled in %v", time.Since(t0))
	if err != nil || !strings.Contains(r, "9 of 11") || strings.Count(r, "is private") != 2 {
		t.Errorf("%q %v", r, err)
	}
	do(map[string]any{"op": "click", "ref": ref("Bhubaneswar")})
	do(map[string]any{"op": "click", "ref": ref("Show password")})
	if s := see(); strings.Contains(s, "hunter2") || !b.Private() {
		t.Errorf("a revealed password leaked or allows a screenshot (private=%v)", b.Private())
	}
	do(map[string]any{"op": "click", "ref": ref("Send")})
	var got string
	if err := b.eval(ctx, b.sessions[b.tab], "document.getElementById('out').textContent", &got); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"name":"Ada Lovelace"`, `"email":"ada@example.com"`, `"born":"1815-12-10"`, `"country":"JP"`, `"plan":"pro"`, `"terms":"on"`, `line two ☕`, `"city":"Bhubaneswar"`, `"far":"deep"`, `"pw":"hunter2secret"`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s missing from %s", want, got)
		}
	}
	do(map[string]any{"op": "click", "ref": ref("Next page")})
	if s := b.Describe(ctx, apps.Window{Class: "brave-browser"}); !strings.Contains(s, "second page") {
		t.Errorf("after following a link: %q", s)
	}
	do(map[string]any{"op": "click", "ref": func() int {
		m := regexp.MustCompile(`\[(\d+)\] button "Alert"`).FindStringSubmatch(b.Describe(ctx, apps.Window{Class: "brave-browser"}))
		n := 0
		fmt.Sscan(m[1], &n)
		return n
	}()})
	if s := b.Describe(ctx, apps.Window{Class: "brave-browser"}); !strings.Contains(s, "Sure?") {
		t.Errorf("dialog not reported: %q", s)
	}
	do(map[string]any{"op": "dialog", "value": "accept"})
	if s := b.Describe(ctx, apps.Window{Class: "brave-browser"}); !strings.Contains(s, "second page") {
		t.Errorf("after the dialog: %q", s)
	}
	for _, u := range []string{"file:///etc/passwd", "javascript:alert(1)", "brave://settings"} {
		if _, err := do(map[string]any{"op": "goto", "url": u}); err == nil {
			t.Errorf("went to %s", u)
		}
	}
}

func TestPressAndCanvas(t *testing.T) {
	b, base := open(t)
	ctx := context.Background()
	if b.Visual() {
		t.Error("plain form page marked Visual")
	}
	do := func(in any) {
		t.Helper()
		raw, _ := json.Marshal(in)
		if _, err := b.Do(ctx, raw); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	do(map[string]any{"op": "goto", "url": base + "/canvas"})
	page := b.Describe(ctx, apps.Window{Class: "brave-browser", Title: "Canvas - Brave"})
	if !b.Visual() {
		t.Error("large visible canvas page not marked Visual")
	}
	m := regexp.MustCompile(`\[(\d+)\] textbox "Type here"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("missing input in outline:\n%s", page)
	}
	var ref int
	fmt.Sscan(m[1], &ref)
	for _, tc := range []struct{ word, key string }{{"apple", "Enter"}, {"banana", "Return"}} {
		do(map[string]any{"op": "fill", "fields": []map[string]any{{"ref": ref, "value": tc.word}}})
		do(map[string]any{"op": "press", "key": tc.key})
	}
	var got string
	if err := b.eval(ctx, b.sessions[b.tab], "document.getElementById('out').textContent", &got); err != nil {
		t.Fatal(err)
	}
	if got != "apple;banana;" {
		t.Errorf("submitted %q, want %q", got, "apple;banana;")
	}
}
