// Package brainink connects swoop to both Brain Ink Desktop and Brain Ink Android
// through the single `brain-ink serve` control socket ($XDG_RUNTIME_DIR/brain-ink/swoop.sock).
package brainink

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"swoop/internal/apps"
)

type BrainInk struct {
	Sock string

	mu    sync.Mutex
	words []string
}

func defaultSock() string {
	if s := strings.TrimSpace(os.Getenv("BRAIN_INK_SWOOP_SOCK")); s != "" {
		return s
	}
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "brain-ink", "swoop.sock")
}

func New() *BrainInk {
	return &BrainInk{Sock: defaultSock()}
}

func (*BrainInk) Name() string  { return "brainink" }
func (*BrainInk) Private() bool { return false }
func (*BrainInk) Close()        {}

func (*BrainInk) Hint() string {
	return `
- brainink works with Brain Ink (both the desktop app and the paired Android tablet) through brain-ink serve. Prefer it over mouse drags or screenshots whenever writing, drawing, asking, imagining, or navigating pages in Brain Ink.
  op is one of:
    context: inspect the open notebook, page number, and list of notebooks (optional target: "desktop" or "tablet").
    write: inject vector handwriting, shapes, arrows, scenes, or sketches directly onto the page using commands (one per line: TEXT x y | text, NOTE | text, BOX x y w h | label, ELLIPSE cx cy rx ry | label, ARROW x1,y1 x2,y2, LINE x1,y1 x2,y2, ERASE ALL, etc.; page is 1200x1700). Never moves the user's cursor.
    ask: run Brain Ink's agent or local Imagine studio on the page (kind: ask, explain, check, draw, answer, or imagine; imagine runs local image generation directly with NO LLM; optional agent: claude, agy, opencode, deepseek; text: the prompt).
    nav: control the app (action: next_page, prev_page, page, open, new, paper, template, undo, redo, export_pdf; value: page number, notebook title, paper colour, or template name).`
}

func (*BrainInk) Inputs() map[string]any {
	return map[string]any{
		"op":       apps.Str("brainink: context, write, ask, or nav"),
		"target":   apps.Str("optional: desktop or tablet"),
		"book":     apps.Str("optional notebook id"),
		"page":     apps.Int("optional page number"),
		"commands": apps.Str("write: pen commands, one per line"),
		"kind":     apps.Str("ask: ask, explain, check, draw, answer, or imagine (local, no LLM)"),
		"agent":    apps.Str("ask: optional agent override (e.g. agy, opencode, deepseek, claude)"),
		"text":     apps.Str("ask: prompt or question"),
		"action":   apps.Str("nav: next_page, prev_page, page, open, new, paper, template, undo, redo, export_pdf"),
		"value":    apps.Str("nav: argument for action (e.g. notebook title, page number, night, grid)"),
	}
}

type response struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error"`
	Target string `json:"target"`
	Book   string `json:"book"`
	Title  string `json:"title"`
	Page   int    `json:"page"`
	Count  int    `json:"count"`
	Books  []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Pages int    `json:"pages"`
	} `json:"books"`
	Text string `json:"text"`
}

func (b *BrainInk) call(ctx context.Context, payload []byte) (response, error) {
	var resp response
	d := net.Dialer{Timeout: 400 * time.Millisecond}
	conn, err := d.DialContext(ctx, "unix", b.Sock)
	if err != nil {
		return resp, fmt.Errorf("brain-ink serve is not running (%w)", err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(90 * time.Second))
	}
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		return resp, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return resp, err
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return resp, err
	}
	if !resp.OK && resp.Error != "" {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

func isBrainInkWindow(w apps.Window) bool {
	c := strings.ToLower(w.Class)
	t := strings.ToLower(w.Title)
	return strings.Contains(c, "brain-ink") || strings.Contains(t, "brain ink")
}

func (b *BrainInk) Describe(ctx context.Context, w apps.Window) string {
	if !isBrainInkWindow(w) {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	resp, err := b.call(cctx, []byte(`{"op":"context"}`))
	if err != nil || !resp.OK {
		return ""
	}
	var names []string
	for _, bk := range resp.Books {
		names = append(names, bk.Title)
	}
	b.mu.Lock()
	b.words = names
	b.mu.Unlock()

	var sb strings.Builder
	fmt.Fprintf(&sb, "Brain Ink (%s): notebook %q, page %d of %d.", resp.Target, resp.Title, resp.Page, resp.Count)
	if len(names) > 1 {
		fmt.Fprintf(&sb, " Notebooks: %s.", strings.Join(names, ", "))
	}
	return sb.String()
}

func (b *BrainInk) Words() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, len(b.words))
	copy(out, b.words)
	return out
}

func (b *BrainInk) Do(ctx context.Context, input json.RawMessage) (string, error) {
	resp, err := b.call(ctx, input)
	if err != nil {
		return "", err
	}
	if resp.Text != "" {
		return resp.Text, nil
	}
	if resp.Title != "" {
		return fmt.Sprintf("Brain Ink (%s): %q page %d/%d", resp.Target, resp.Title, resp.Page, resp.Count), nil
	}
	return "OK", nil
}
