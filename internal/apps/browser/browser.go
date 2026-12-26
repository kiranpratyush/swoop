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
	tab      string // current target
	words    []string
	bare     bool // a private value is readable on screen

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
  op is one of: fill (fields: [{"ref": 3, "value": "Ada"}, ...]: give every field you can in one go; for a select the option's text, for checkboxes true or false, dates as 2026-12-31), click (ref), press (key: Enter, Tab, Escape, ArrowDown...), goto (url), back, forward, reload, scroll (to: down, up, top, bottom, or text to find), read (the whole page's text), tabs (list), tab (query: switch to the tab with this in its title), new_tab (url), close_tab, dialog (value: accept or dismiss).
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

func (b *Browser) session(ctx context.Context, id string) (string, error) {
	if s := b.sessions[id]; s != "" {
		return s, nil
	}
	var r struct {
		SessionID string `json:"sessionId"`
	}
	if err := b.c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": id, "flatten": true}, &r); err != nil {
		return "", err
	}
	b.sessions[id] = r.SessionID
	return r.SessionID, b.c.call(ctx, r.SessionID, "Page.enable", nil, nil)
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
	showing := ""
	for _, t := range match { // the same title twice: ask them
		s, err := b.session(ctx, t.ID)
		if err != nil {
			delete(b.sessions, t.ID)
			continue
		}
		var on bool
		if b.eval(ctx, s, `document.visibilityState === "visible"`, &on) == nil && on {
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

func (b *Browser) Describe(ctx context.Context, w apps.Window) string {
	if !isBrowser.MatchString(w.Class) { // also when the compositor cannot say what has focus
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.bare = false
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
	}
	if err := b.page(ctx, s, "swoop.outline(9000)", &o); err != nil {
		return "" // a page that draws itself, or one we may not enter: use the screen
	}
	b.bare = o.Bare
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
		return "", errors.New("not connected to a browser: the user has to switch on remote debugging at brave://inspect/#remote-debugging and allow it; until then use open_url, mouse and keys")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if b.tab == "" {
		// Nothing has been shown yet, so there is no page that could be meant.
		if a.Op != "tabs" && a.Op != "tab" && a.Op != "new_tab" {
			return "", errors.New("no page has been shown to you yet: give the browser focus first, or use op tab or new_tab")
		}
		if err := b.find(ctx, ""); err != nil {
			return "", err
		}
	}
	s, err := b.session(ctx, b.tab)
	if err != nil {
		delete(b.sessions, b.tab)
		b.tab = ""
		return "", err
	}
	text, err := b.do(ctx, s, a)
	if err == nil && a.Op != "tabs" && a.Op != "read" && a.Op != "close_tab" && b.dialog(s) == "" {
		b.settle(ctx, s)
	}
	return text, err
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
	case "dialog":
		b.emu.Lock()
		delete(b.dialogs, s)
		b.emu.Unlock()
		return "done", b.c.call(ctx, s, "Page.handleJavaScriptDialog", map[string]any{"accept": a.Value == "accept"}, nil)
	case "tabs", "tab":
		ts, err := b.targets(ctx)
		if err != nil {
			return "", err
		}
		var list []string
		for _, t := range ts {
			if a.Op == "tab" && a.Query != "" && strings.Contains(strings.ToLower(t.Title+" "+t.URL), strings.ToLower(a.Query)) {
				b.tab = t.ID
				return "switched to " + t.Title, b.c.call(ctx, "", "Target.activateTarget", map[string]any{"targetId": t.ID}, nil)
			}
			list = append(list, t.Title)
		}
		if a.Op == "tab" {
			return "", fmt.Errorf("no tab like %q; open are: %s", a.Query, strings.Join(list, "; "))
		}
		return strings.Join(list, "\n"), nil
	case "new_tab":
		if a.URL == "" {
			a.URL = "about:blank"
		} else if err := web(a.URL); err != nil {
			return "", err
		}
		var r struct {
			TargetID string `json:"targetId"`
		}
		err := b.c.call(ctx, "", "Target.createTarget", map[string]any{"url": a.URL}, &r)
		b.tab = r.TargetID
		if err == nil {
			if s, err = b.session(ctx, b.tab); err == nil {
				b.settle(ctx, s)
			}
		}
		return "opened", err
	case "close_tab":
		id := b.tab
		b.tab = ""
		delete(b.sessions, id)
		return "closed", b.c.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": id}, nil)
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

var keys = map[string]struct {
	code int
	text string
}{
	"enter": {13, "\r"}, "tab": {9, ""}, "escape": {27, ""}, "backspace": {8, ""}, "delete": {46, ""}, "space": {32, " "},
	"arrowup": {38, ""}, "arrowdown": {40, ""}, "arrowleft": {37, ""}, "arrowright": {39, ""}, "home": {36, ""}, "end": {35, ""}, "pageup": {33, ""}, "pagedown": {34, ""},
}

var keyName = map[string]string{"enter": "Enter", "tab": "Tab", "escape": "Escape", "backspace": "Backspace", "delete": "Delete", "space": " ",
	"arrowup": "ArrowUp", "arrowdown": "ArrowDown", "arrowleft": "ArrowLeft", "arrowright": "ArrowRight", "home": "Home", "end": "End", "pageup": "PageUp", "pagedown": "PageDown"}

func (b *Browser) press(ctx context.Context, s, key string) error {
	k := strings.ToLower(key)
	v, ok := keys[k]
	if !ok {
		return fmt.Errorf("unknown key %q", key)
	}
	p := map[string]any{"type": "keyDown", "key": keyName[k], "code": keyName[k], "windowsVirtualKeyCode": v.code}
	if v.text != "" {
		p["text"] = v.text
	}
	if err := b.c.call(ctx, s, "Input.dispatchKeyEvent", p, nil); err != nil {
		return err
	}
	p["type"] = "keyUp"
	delete(p, "text")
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
