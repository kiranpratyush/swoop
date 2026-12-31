// Package browser works in Brave, Chrome and other Chromium browsers through their
// DevTools connection: it reads the page itself rather than a picture of it. The user
// switches this on once, at brave://inspect/#remote-debugging.
package browser

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"swoop/internal/apps"
)

//go:embed page.js
var pageJS string

type Browser struct {
	// Ask is told when the browser is waiting for the user to allow the connection.
	Ask func(string)

	mu       sync.Mutex
	c        *cdp
	tried    string // address last dialled: a refusal is not asked again
	sessions map[string]string
	tab      string      // current target
	front    apps.Window // what had the focus when last asked, empty where nothing can say
	words    []string
	kept     []entry
	bare     bool // a private value is readable on screen
	visual   bool // the page has a large visible canvas that needs a screenshot

	emu     sync.Mutex // guards what events write
	dialogs map[string]string
}

func New() *Browser {
	return &Browser{Ask: func(string) {}, sessions: map[string]string{}, dialogs: map[string]string{}}
}

func (*Browser) Name() string { return "browser" }

func (*Browser) Hint() string {
	return `
- browser works in the current tab directly. When a browser has focus you get an outline of the page instead of a screenshot, with a [ref] number for everything you can use; call for a screenshot only if looks matter or the outline lacks something. Prefer it over mouse and keys on web pages.
  op is one of: fill (fields: [{"ref": 3, "value": "Ada"}, ...]: give every field you can in one go; for a select the option's text, for checkboxes true or false, dates as 2026-12-31), click (ref), press (key: Enter, Tab, Escape, ArrowDown...), goto (url), back, forward, reload, scroll (to: down, up, top, bottom, or text to find), read (the whole page's text), keep (ref: remembers the entry that this ref is in and all entries beside it that are built alike, with their links; to: "one" keeps it alone), forget (what was kept), tabs (list), tab (query: switch to the tab with this in its title), new_tab (url), close_tab (the current one, or the one that query names), close_others (all but the current one, or the one query names: use it to close many at once), dialog (value: accept or dismiss).
  The outline leaves out where links lead; keep has it. Whatever you have kept, write {{kept}} in the text of any action (a file you create, a mail; not a command) and all of it is put there, numbered: never copy entries by hand. How to reach more of them is up to you: scroll, press what the page offers, go to the next page, change the search; then keep again, which adds only what is new. Several such rounds fit into one turn.
  Forms: map what the user said to the labels, fill everything at once, then check the outline for INVALID or required fields still empty. Fields that suggest choices as you type show them in the next outline; click the right one. Never invent personal details: fill what you know and ask for the rest. Fields marked private (passwords, cards, codes) are for the user: leave them, and say so. Do not submit unless told to.`
}

func (*Browser) Inputs() map[string]any {
	return map[string]any{
		"ref": apps.Int("browser: element number from the outline"), "url": apps.Str("open_url, browser: full https address"),
		"value": apps.Str("browser dialog: accept or dismiss"), "key": apps.Str("browser press: key name"),
		"fields": map[string]any{"type": "array", "description": "browser fill: every field to set", "items": map[string]any{
			"type": "object", "required": []string{"ref", "value"}, "properties": map[string]any{"ref": map[string]any{"type": "integer"}, "value": map[string]any{"type": "string"}}}},
	}
}

func (b *Browser) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.c != nil {
		b.c.ws.CloseNow()
	}
}

// Switch is where the user allows the connection, in each browser under its own name.
const Switch = "chrome://inspect/#remote-debugging (or brave://, edge://)"

// Offered reports whether a browser on this computer has it switched on.
func (b *Browser) Offered() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.alive() {
		return true
	}
	for _, f := range portFiles() {
		if _, err := address(f); err == nil {
			return true
		}
	}
	return false
}

// Warm connects ahead of need, because the browser may ask the user first.
func (b *Browser) Warm() {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b.connect(ctx)
}

func (b *Browser) alive() bool {
	if b.c == nil {
		return false
	}
	select {
	case <-b.c.done:
		b.c, b.tab, b.sessions = nil, "", map[string]string{}
		return false
	default:
		return true
	}
}

func (b *Browser) connect(ctx context.Context) {
	b.mu.Lock()
	if b.alive() {
		b.mu.Unlock()
		return
	}
	addr := ""
	for _, f := range portFiles() {
		if a, err := address(f); err == nil {
			addr = a
			break
		}
	}
	if addr == "" || addr == b.tried {
		b.mu.Unlock()
		return
	}
	b.tried = addr
	b.mu.Unlock()
	slow := time.AfterFunc(700*time.Millisecond, func() { b.Ask("Click Allow in the browser to let swoop work in it.") })
	c, err := dial(ctx, addr) // may wait for the user, so nothing is locked
	slow.Stop()
	if err != nil {
		if strings.Contains(err.Error(), "refused") { // a file left by a closed browser
			b.mu.Lock()
			b.tried = ""
			b.mu.Unlock()
		}
		return
	}
	c.events = b.event
	go c.read()
	b.mu.Lock()
	b.c, b.tab, b.sessions = c, "", map[string]string{}
	b.mu.Unlock()
}

func (b *Browser) event(session, method string, params json.RawMessage) {
	b.emu.Lock()
	defer b.emu.Unlock()
	switch method {
	case "Page.javascriptDialogOpening":
		var p struct{ Type, Message string }
		json.Unmarshal(params, &p)
		b.dialogs[session] = fmt.Sprintf("%s: %q", p.Type, p.Message)
	case "Page.javascriptDialogClosed":
		delete(b.dialogs, session)
	}
}

func (b *Browser) dialog(session string) string {
	b.emu.Lock()
	defer b.emu.Unlock()
	return b.dialogs[session]
}

type target struct {
	ID    string `json:"targetId"`
	Type  string
	Title string
	URL   string
}

func (b *Browser) targets(ctx context.Context) ([]target, error) {
	var r struct{ TargetInfos []target }
	if err := b.c.call(ctx, "", "Target.getTargets", nil, &r); err != nil {
		return nil, err
	}
	var out []target
	for _, t := range r.TargetInfos {
		if t.Type == "page" && !strings.HasPrefix(t.URL, "devtools://") {
			out = append(out, t)
		}
	}
	return out, nil
}

func (b *Browser) attach(ctx context.Context, id string) (string, error) {
	var r struct {
		SessionID string `json:"sessionId"`
	}
	err := b.c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": id, "flatten": true}, &r)
	return r.SessionID, err
}

func (b *Browser) session(ctx context.Context, id string) (string, error) {
	if s := b.sessions[id]; s != "" {
		return s, nil
	}
	s, err := b.attach(ctx, id)
	if err != nil {
		return "", err
	}
	b.sessions[id] = s
	return s, b.c.call(ctx, s, "Page.enable", nil, nil)
}

// find picks the tab the user is looking at: the window title carries the tab's.
func (b *Browser) find(ctx context.Context, title string) error {
	ts, err := b.targets(ctx)
	if err != nil {
		return err
	}
	if len(ts) == 0 {
		return errors.New("no tab is open")
	}
	var match []target
	for _, t := range ts {
		if title == "" || t.Title != "" && strings.HasPrefix(title, t.Title) {
			match = append(match, t)
		}
	}
	if len(match) == 1 {
		b.tab = match[0].ID
		return nil
	}
	if len(match) == 0 { // another browser, or a title that is just changing
		return errors.New("no tab matches the window title")
	}
	// The same title twice: ask them, all at once. One that is asleep does not answer, and
	// is not the one being looked at either.
	ask, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	on := make([]bool, len(match))
	var all sync.WaitGroup
	for i, t := range match {
		s := b.sessions[t.ID]
		all.Go(func() {
			if s == "" {
				var err error
				if s, err = b.attach(ask, t.ID); err != nil {
					return
				}
				defer b.c.call(ask, "", "Target.detachFromTarget", map[string]any{"sessionId": s}, nil)
			}
			b.eval(ask, s, `document.visibilityState === "visible"`, &on[i])
		})
	}
	all.Wait()
	showing := ""
	for i, t := range match {
		if on[i] {
			if showing != "" {
				return errors.New("cannot tell which of two tabs has focus")
			}
			showing = t.ID
		}
	}
	if showing == "" {
		return errors.New("cannot tell which tab is showing")
	}
	b.tab = showing
	return nil
}

type evaluated struct {
	Result           struct{ Value json.RawMessage }
	ExceptionDetails *struct{ Exception struct{ Description string } }
}

func (r *evaluated) into(out any) error {
	if r.ExceptionDetails != nil {
		msg, _, _ := strings.Cut(r.ExceptionDetails.Exception.Description, "\n")
		return errors.New(strings.TrimPrefix(msg, "Error: "))
	}
	if out == nil || r.Result.Value == nil {
		return nil
	}
	return json.Unmarshal(r.Result.Value, out)
}

func (b *Browser) eval(ctx context.Context, session, js string, out any) error {
	var r evaluated
	if err := b.c.call(ctx, session, "Runtime.evaluate", map[string]any{"expression": js, "returnByValue": true}, &r); err != nil {
		return err
	}
	return r.into(out)
}

// page runs swoop's own code in the tab's isolated world.
func (b *Browser) page(ctx context.Context, session, js string, out any) error {
	var tree struct {
		FrameTree struct{ Frame struct{ ID string } }
	}
	if err := b.c.call(ctx, session, "Page.getFrameTree", nil, &tree); err != nil {
		return err
	}
	var world struct{ ExecutionContextID int }
	// Asking for a world by the same name returns the one that is already there.
	if err := b.c.call(ctx, session, "Page.createIsolatedWorld", map[string]any{"frameId": tree.FrameTree.Frame.ID, "worldName": "swoop"}, &world); err != nil {
		return err
	}
	var has bool
	run := func(js string, out any) error {
		var r evaluated
		if err := b.c.call(ctx, session, "Runtime.evaluate", map[string]any{"expression": js, "contextId": world.ExecutionContextID,
			"returnByValue": true, "awaitPromise": true, "userGesture": true}, &r); err != nil {
			return err
		}
		return r.into(out)
	}
	if err := run("!!globalThis.swoop", &has); err != nil {
		return err
	}
	if !has {
		if err := run(pageJS+"\n0", nil); err != nil {
			return err
		}
	}
	return run(js, out)
}

var isBrowser = regexp.MustCompile(`(?i)brave|chrom|edge`)

// Loads reports whether pages come and go in the window. One without a name may be a browser.
func (b *Browser) Loads(w apps.Window) bool {
	return w.Class == "" || isBrowser.MatchString(w.Class)
}

// State spares the model the try.
func (b *Browser) State() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.alive() || b.front.Class != "" && !isBrowser.MatchString(b.front.Class) {
		return ""
	}
	return "The browser tool is not connected and cannot be used now: work in web pages by the screenshot, with mouse, keys and open_url."
}

func (b *Browser) Describe(ctx context.Context, w apps.Window) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.front = w
	if !isBrowser.MatchString(w.Class) { // also when the compositor cannot say what has focus
		return ""
	}
	b.bare, b.visual = false, false
	if !b.alive() {
		go b.connect(context.Background()) // for next time
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if err := b.find(ctx, w.Title); err != nil {
		b.tab = "" // a wrong guess would act on a page nobody is looking at
		return ""
	}
	s, err := b.session(ctx, b.tab)
	if err != nil {
		delete(b.sessions, b.tab)
		return ""
	}
	if d := b.dialog(s); d != "" {
		return "The browser has focus. A dialog blocks the page, " + d + ". Answer it with op dialog."
	}
	var o struct {
		URL, Title, Pos, Text string
		Cut                   bool
		Frames                int
		Bare                  bool
		Canvas                bool
	}
	if err := b.page(ctx, s, "swoop.outline(9000)", &o); err != nil {
		return "" // a page that draws itself, or one we may not enter: use the screen
	}
	b.bare, b.visual = o.Bare, o.Canvas
	if len(o.Text) < 20 || o.Frames > 0 && len(o.Text) < 400 {
		return "" // what matters is inside a frame from another site
	}
	b.words = words(o.Title + " " + o.Text)
	var out strings.Builder
	fmt.Fprintf(&out, "The browser has focus.\nPage %q at %s. %s\n%s", o.Title, clean(o.URL), o.Pos, o.Text)
	if o.Cut {
		out.WriteString("\n(outline cut short; scroll or read for more)")
	}
	if o.Frames > 0 {
		out.WriteString("\n(part of the page is a frame from another site, which only a screenshot shows)")
	}
	return out.String()
}

// clean drops the query from an address: it is long, and may hold tokens.
func clean(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if len(u.RawQuery) > 80 {
		u.RawQuery = "…"
	}
	u.Fragment = ""
	return u.String()
}

var capital = regexp.MustCompile(`\b[A-Z][\p{L}\p{N}]{3,20}\b`)

func words(s string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range capital.FindAllString(s, -1) {
		if !seen[w] && len(out) < 60 {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// Private reports that the page shows a password or the like in plain text.
func (b *Browser) Private() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bare
}

// Visual reports that the page has a large visible canvas that a text outline misses.
func (b *Browser) Visual() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.visual
}

func (b *Browser) Words() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.words
}

type input struct {
	Op, URL, Key, To, Query, Value string
	Ref                            int
	Fields                         []struct {
		Ref   int
		Value string
	}
}

func (b *Browser) Do(ctx context.Context, raw json.RawMessage) (string, error) {
	var a input
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return "", errors.New("not connected to a browser: the user has to switch on remote debugging at " + Switch + " and allow it. Until then use open_url, mouse and keys, and do not try browser again for this request")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	switch a.Op {
	case "tabs", "tab", "new_tab", "close_others":
		return b.tabs(ctx, a)
	case "close_tab":
		if a.Query != "" || b.tab != "" {
			return b.tabs(ctx, a)
		}
	}
	if b.tab == "" { // nothing has been shown yet, so there is no page that could be meant
		return "", errors.New("no page has been shown to you yet: give the browser focus first, or use op tab or new_tab")
	}
	s, err := b.session(ctx, b.tab)
	if err != nil {
		delete(b.sessions, b.tab)
		b.tab = ""
		return "", err
	}
	text, err := b.do(ctx, s, a)
	if errors.Is(err, context.DeadlineExceeded) {
		return "", errors.New("the page does not respond")
	}
	if err == nil && a.Op != "read" && a.Op != "keep" && b.dialog(s) == "" {
		b.settle(ctx, s)
	}
	return text, err
}

// tabs works on the list of tabs. It never asks the pages themselves anything they have to
// answer, because tabs in the background may be asleep or busy.
func (b *Browser) tabs(ctx context.Context, a input) (string, error) {
	if a.Op == "new_tab" {
		if a.URL == "" {
			a.URL = "about:blank"
		} else if err := web(a.URL); err != nil {
			return "", err
		}
		var r struct {
			TargetID string `json:"targetId"`
		}
		if err := b.c.call(ctx, "", "Target.createTarget", map[string]any{"url": a.URL}, &r); err != nil {
			return "", err
		}
		b.tab = r.TargetID
		return "opened", b.arrive(ctx)
	}
	ts, err := b.targets(ctx)
	if err != nil {
		return "", err
	}
	var hit, rest []target
	var list []string
	for _, t := range ts {
		list = append(list, t.Title)
		if a.Query == "" && t.ID == b.tab || a.Query != "" && strings.Contains(strings.ToLower(t.Title+" "+t.URL), strings.ToLower(a.Query)) {
			hit = append(hit, t)
		} else {
			rest = append(rest, t)
		}
	}
	if a.Op == "tabs" {
		return strings.Join(list, "\n"), nil
	}
	if len(hit) == 0 {
		return "", fmt.Errorf("no tab like %q; open are: %s", a.Query, strings.Join(list, "; "))
	}
	switch a.Op {
	case "tab":
		b.tab = hit[0].ID
		if err := b.c.call(ctx, "", "Target.activateTarget", map[string]any{"targetId": b.tab}, nil); err != nil {
			return "", err
		}
		return "switched to " + hit[0].Title, b.arrive(ctx)
	case "close_others":
		if a.Query != "" {
			b.tab = hit[0].ID
			b.c.call(ctx, "", "Target.activateTarget", map[string]any{"targetId": b.tab}, nil)
		}
		return b.shut(ctx, rest)
	}
	if len(hit) > 1 {
		var names []string
		for _, t := range hit {
			names = append(names, t.Title)
		}
		return "", fmt.Errorf("%q fits several tabs, be more exact: %s", a.Query, strings.Join(names, "; "))
	}
	return b.shut(ctx, hit)
}

// arrive waits a moment for the tab just switched to. A sleeping one takes longer to wake
// than is worth waiting for: the next look at the screen shows how far it is.
func (b *Browser) arrive(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if s, err := b.session(ctx, b.tab); err == nil {
		b.settle(ctx, s)
	} else {
		delete(b.sessions, b.tab)
	}
	return nil
}

// shut closes tabs and makes sure of it: a page can ask whether to leave and stay open.
func (b *Browser) shut(ctx context.Context, ts []target) (string, error) {
	left := map[string]string{}
	for _, t := range ts {
		if err := b.c.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": t.ID}, nil); err != nil {
			return "", err
		}
		left[t.ID] = t.Title
	}
	for end := time.Now().Add(700 * time.Millisecond); len(left) > 0 && time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		now, err := b.targets(ctx)
		if err != nil {
			return "", err
		}
		open := map[string]bool{}
		for _, t := range now {
			open[t.ID] = true
		}
		for id := range left {
			if !open[id] {
				delete(left, id)
				delete(b.sessions, id)
				if id == b.tab {
					b.tab = ""
				}
			}
		}
	}
	text := fmt.Sprintf("closed %d", len(ts)-len(left))
	if len(left) > 0 {
		var names []string
		for _, n := range left {
			names = append(names, n)
		}
		return "", fmt.Errorf("%s, but still open, probably asking whether to leave: %s", text, strings.Join(names, "; "))
	}
	return text, nil
}

// settle waits for the page to finish reacting. Following a link destroys the world the
// question was asked in; asking again then waits for the new page.
func (b *Browser) settle(ctx context.Context, s string) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for ctx.Err() == nil && b.dialog(s) == "" {
		if b.page(ctx, s, "swoop.quiet(2000)", nil) == nil {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func arg(v any) string { b, _ := json.Marshal(v); return string(b) }

func web(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("this needs a full http or https address")
	}
	return nil
}

func (b *Browser) do(ctx context.Context, s string, a input) (string, error) {
	switch a.Op {
	case "fill":
		return b.fill(ctx, s, a)
	case "click":
		return b.click(ctx, s, a.Ref)
	case "press":
		return "pressed", b.press(ctx, s, a.Key)
	case "goto":
		if err := web(a.URL); err != nil {
			return "", err
		}
		var r struct{ ErrorText string }
		if err := b.c.call(ctx, s, "Page.navigate", map[string]any{"url": a.URL}, &r); err != nil {
			return "", err
		}
		if r.ErrorText != "" {
			return "", errors.New(r.ErrorText)
		}
		return "loaded", nil
	case "back":
		return "went back", b.eval(ctx, s, "history.back()", nil)
	case "forward":
		return "went forward", b.eval(ctx, s, "history.forward()", nil)
	case "reload":
		return "reloaded", b.c.call(ctx, s, "Page.reload", nil, nil)
	case "scroll":
		var r string
		err := b.page(ctx, s, "swoop.scroll("+arg(a.To)+")", &r)
		return r, err
	case "read":
		var r string
		err := b.page(ctx, s, "swoop.read()", &r)
		return r, err
	case "keep":
		return b.keep(ctx, s, a)
	case "forget":
		b.kept = nil
		return "forgotten", nil
	case "dialog":
		b.emu.Lock()
		delete(b.dialogs, s)
		b.emu.Unlock()
		return "done", b.c.call(ctx, s, "Page.handleJavaScriptDialog", map[string]any{"accept": a.Value == "accept"}, nil)
	}
	return "", fmt.Errorf("unknown browser op %q", a.Op)
}

func (b *Browser) click(ctx context.Context, s string, ref int) (string, error) {
	var at struct {
		X, Y *float64
		Name string
	}
	if err := b.page(ctx, s, fmt.Sprintf("swoop.where(%d)", ref), &at); err != nil {
		return "", err
	}
	if at.X != nil && at.Y != nil {
		b.c.call(ctx, s, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
		mouse := func(ctx context.Context, kind string, n int) error {
			p := map[string]any{"type": kind, "x": *at.X, "y": *at.Y, "button": "left", "clickCount": n}
			if n == 0 {
				p["button"] = "none"
			}
			return b.c.call(ctx, s, "Input.dispatchMouseEvent", p, nil)
		}
		if err := mouse(ctx, "mouseMoved", 0); err != nil {
			return "", err
		}
		if err := mouse(ctx, "mousePressed", 1); err != nil {
			return "", err
		}
		// The page may open a dialog on release, and then never answers.
		rel, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		if err := mouse(rel, "mouseReleased", 1); err != nil && rel.Err() == nil {
			return "", err
		}
	}
	return fmt.Sprintf("clicked %q", at.Name), nil
}

type keySpec struct {
	name, code string
	vk         int
	text       string
}

var keys = map[string]keySpec{
	"enter":      {"Enter", "Enter", 13, "\r"},
	"tab":        {"Tab", "Tab", 9, ""},
	"escape":     {"Escape", "Escape", 27, ""},
	"backspace":  {"Backspace", "Backspace", 8, ""},
	"delete":     {"Delete", "Delete", 46, ""},
	"space":      {" ", "Space", 32, " "},
	"arrowup":    {"ArrowUp", "ArrowUp", 38, ""},
	"arrowdown":  {"ArrowDown", "ArrowDown", 40, ""},
	"arrowleft":  {"ArrowLeft", "ArrowLeft", 37, ""},
	"arrowright": {"ArrowRight", "ArrowRight", 39, ""},
	"home":       {"Home", "Home", 36, ""},
	"end":        {"End", "End", 35, ""},
	"pageup":     {"PageUp", "PageUp", 33, ""},
	"pagedown":   {"PageDown", "PageDown", 34, ""},
}

var keyAlias = map[string]string{
	"return": "enter", "kp_enter": "enter",
	"esc": "escape", "del": "delete",
	"up": "arrowup", "down": "arrowdown", "left": "arrowleft", "right": "arrowright",
	"page_up": "pageup", "page_down": "pagedown",
}

func (b *Browser) press(ctx context.Context, s, key string) error {
	k := strings.ToLower(strings.TrimSpace(key))
	if alias, ok := keyAlias[k]; ok {
		k = alias
	}
	v, ok := keys[k]
	if !ok {
		return fmt.Errorf("unknown key %q", key)
	}
	// Keys go to a tab that thinks it has focus, whichever window really does.
	b.c.call(ctx, s, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	p := map[string]any{
		"type":                  "keyDown",
		"key":                   v.name,
		"code":                  v.code,
		"windowsVirtualKeyCode": v.vk,
		"nativeVirtualKeyCode":  v.vk,
	}
	if v.text != "" {
		p["text"] = v.text
		p["unmodifiedText"] = v.text
	}
	if err := b.c.call(ctx, s, "Input.dispatchKeyEvent", p, nil); err != nil {
		return err
	}
	p["type"] = "keyUp"
	delete(p, "text")
	delete(p, "unmodifiedText")
	return b.c.call(ctx, s, "Input.dispatchKeyEvent", p, nil)
}

// fill sets every field it can and reports the ones that did not take, so one bad
// value does not cost the rest.
func (b *Browser) fill(ctx context.Context, s string, a input) (string, error) {
	if len(a.Fields) == 0 {
		return "", errors.New("fill needs fields")
	}
	// Input goes to a tab that thinks it has focus, whichever window really does.
	b.c.call(ctx, s, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	var problems []string
	done := 0
	for _, f := range a.Fields {
		if err := b.fillOne(ctx, s, f.Ref, f.Value); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			problems = append(problems, err.Error())
			continue
		}
		done++
	}
	text := fmt.Sprintf("%d of %d fields set", done, len(a.Fields))
	if len(problems) > 0 {
		text += "; " + strings.Join(problems, "; ")
	}
	if done == 0 {
		return "", errors.New(text)
	}
	return text, nil
}

func (b *Browser) fillOne(ctx context.Context, s string, ref int, value string) error {
	var how, wrong string
	if err := b.page(ctx, s, fmt.Sprintf("swoop.prepare(%d, %s)", ref, arg(value)), &how); err != nil {
		return err
	}
	switch how {
	case "click":
		_, err := b.click(ctx, s, ref)
		return err
	case "type":
		var err error
		if value == "" {
			err = b.press(ctx, s, "delete")
		} else {
			err = b.c.call(ctx, s, "Input.insertText", map[string]any{"text": value}, nil)
		}
		if err != nil {
			return err
		}
		if err := b.page(ctx, s, fmt.Sprintf("swoop.verify(%d, %s)", ref, arg(value)), &wrong); err != nil {
			return err
		}
		if wrong != "" {
			return errors.New(wrong)
		}
	}
	return nil
}
