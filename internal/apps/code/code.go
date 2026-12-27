// Package code works in VS Code through the bridge extension in /vscode.
package code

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
	"swoop/internal/dirs"
)

type Code struct {
	Dir string // where the extension puts its sockets

	mu    sync.Mutex
	conns map[string]*conn // by socket: one per VS Code window
	last  string           // the window worked in most recently; empty if none could be reached
	front apps.Window      // the VS Code window in front when last looked, if it was one
	words []string
}

type conn struct {
	c net.Conn
	r *bufio.Reader
}

func New() *Code {
	return &Code{Dir: filepath.Join(dirs.Private(), "swoop-code"), conns: map[string]*conn{}}
}

func (*Code) Name() string { return "code" }

func (*Code) Hint() string {
	return `
- code works in VS Code directly, whichever window has focus. Prefer it over mouse and keys for anything in the editor. When VS Code has focus you get the open file as numbered lines instead of a screenshot; call for a screenshot only if you need to see something else.
  op is one of: open (path: a path, or a spoken name such as "user service"; line), goto (line, or query: a function, class or text in this file), create (path relative to the folder, text), edit (from_line, to_line, text: replaces those lines; without to_line it inserts before from_line; empty text deletes), insert (text: at the cursor, over any selection), select (from_line, to_line), rename (query: current name, text: new name, everywhere), find (query: files by name), search (query: text in all files), command (name: save, save_all, undo, redo, format, comment, close_tab, next_tab, previous_tab, back, forward, definition, references, quick_fix, organize_imports, next_problem, problems, explorer, sidebar, hide_sidebar, source_control, split, run, debug, stop, step_over, step_into, step_out, continue, breakpoint, run_tests, run_test_here, copy, cut, paste, select_all, select_more, suggest, accept, delete_line, duplicate_line, move_line_up, move_line_down, indent, outdent, hover, implementation, new_file, reopen_tab). To run a command use the tool run, with the folder that is open here.
  The user may have no keyboard, so everything has to work by voice. Run commands only when they ask for that.
  When the user dictates code ("public static void main", "for i from zero to n"), write what they mean as correct code in the file's language and style, with the right symbols, case and indentation, where the cursor is or where it belongs. Write what they dictated and no more. Line numbers shift after an edit, so make several edits from the bottom up. Files are saved only when asked or before running.`
}

func (*Code) Inputs() map[string]any {
	return map[string]any{
		"op": apps.Str("code, browser, window: what to do"), "path": apps.Str("code: file"), "query": apps.Str("code, browser: what to look for"),
		"line": apps.Int("code: line number"), "from_line": apps.Int("code: first line"), "to_line": apps.Int("code: last line"),
		"name": apps.Str("code command, or launch_app: the name"), "text": apps.Str("the text"),
	}
}

func (c *Code) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, x := range c.conns {
		x.c.Close()
	}
}

type state struct {
	Focused  bool
	At       int64
	Folders  []string
	File     string
	Lang     string
	Line     int
	Col      int
	Lines    int
	Dirty    bool
	Indent   string
	Selected []int
	Text     string
	Names    []string
	Tabs     []string
	Problems []string
}

type response struct {
	Text    string
	Error   string
	Context state
}

func (c *Code) call(ctx context.Context, sock string, req map[string]any) (*response, error) {
	x := c.conns[sock]
	if x == nil {
		n, err := dial(sock, 200*time.Millisecond)
		if err != nil {
			os.Remove(sock) // left by an editor that did not exit cleanly
			return nil, err
		}
		x = &conn{n, bufio.NewReaderSize(n, 1<<16)}
		c.conns[sock] = x
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(8 * time.Second)
	}
	x.c.SetDeadline(deadline)
	b, _ := json.Marshal(req)
	_, err := x.c.Write(append(b, '\n'))
	var line []byte
	if err == nil {
		line, err = x.r.ReadBytes('\n')
	}
	var r response
	if err == nil {
		err = json.Unmarshal(line, &r)
	}
	if err != nil { // a late answer must not be taken for the next one
		x.c.Close()
		delete(c.conns, sock)
		return nil, fmt.Errorf("VS Code did not answer: %w", err)
	}
	return &r, nil
}

func (c *Code) sockets() []string {
	s, _ := filepath.Glob(filepath.Join(c.Dir, "*.sock"))
	return s
}

// pick finds the window to work in: the focused one, else the last that was.
// pick finds the window that w is, or without a title the one used last. A window may have
// no bridge, as while it starts, and another must not be taken for it.
func (c *Code) pick(ctx context.Context, w apps.Window) (string, *state, error) {
	var best *state
	where, others := "", false
	for _, s := range c.sockets() {
		r, err := c.call(ctx, s, map[string]any{"op": "context"})
		if err != nil {
			continue
		}
		if w.Title != "" && !r.Context.Focused && !r.Context.titled(w.Title) { // it hears of a focus change late
			others = true
			continue
		}
		if best == nil || r.Context.Focused && !best.Focused || r.Context.Focused == best.Focused && r.Context.At > best.At {
			best, where = &r.Context, s
		}
	}
	if best == nil && others {
		return "", nil, errors.New("the VS Code window in front cannot be reached through code. It may still be starting: try once more, and then use mouse and keys")
	}
	if best == nil {
		return "", nil, errors.New("VS Code is not running with the swoop extension (swoop setup vscode)")
	}
	return where, best, nil
}

// titled reports whether a window's title is that of this one: it names the folder, or
// without one the file.
func (s *state) titled(title string) bool {
	parts := strings.Split(title, " - ")
	name := filepath.Base(s.File)
	if len(s.Folders) > 0 {
		name = filepath.Base(s.Folders[0])
		parts = parts[min(1, len(parts)-1):] // a file may be called like another folder
	} else if s.File == "" {
		return len(parts) == 1
	}
	for _, p := range parts {
		if strings.TrimSpace(strings.TrimLeft(p, "● ")) == name {
			return true
		}
	}
	return false
}

func isCode(w apps.Window) bool {
	return w == apps.Window{} || strings.Contains(strings.ToLower(w.Class), "code")
}

func (c *Code) Describe(ctx context.Context, w apps.Window) string {
	if !isCode(w) {
		c.mu.Lock()
		c.front = apps.Window{}
		c.mu.Unlock()
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.front = w
	where, s, err := c.pick(ctx, w)
	if err != nil {
		c.last = "" // what is done next is not meant for the window before
		return ""
	}
	if (w == apps.Window{} && !s.Focused) { // VS Code hears of a focus change late
		return ""
	}
	c.last, c.words = where, s.Names
	return s.describe()
}

func (s *state) describe() string {
	var b strings.Builder
	b.WriteString("VS Code has focus")
	if len(s.Folders) > 0 {
		fmt.Fprintf(&b, ", folder %s", strings.Join(s.Folders, ", "))
	} else {
		b.WriteString(", no folder open")
	}
	if s.File == "" {
		b.WriteString(". No file is open.")
		return b.String()
	}
	fmt.Fprintf(&b, ".\nFile %s (%s, %d lines, indented with %s", s.File, s.Lang, s.Lines, s.Indent)
	if s.Dirty {
		b.WriteString(", unsaved")
	}
	fmt.Fprintf(&b, "). Cursor at line %d, column %d.", s.Line, s.Col)
	if len(s.Selected) == 2 {
		fmt.Fprintf(&b, " Lines %d-%d are selected.", s.Selected[0], s.Selected[1])
	}
	if len(s.Tabs) > 1 {
		fmt.Fprintf(&b, "\nOpen tabs: %s", strings.Join(s.Tabs, ", "))
	}
	if len(s.Problems) > 0 {
		fmt.Fprintf(&b, "\nErrors: %s", strings.Join(s.Problems, "; "))
	}
	fmt.Fprintf(&b, "\n%s", s.Text)
	return b.String()
}

func (*Code) Private() bool { return false }

// Quick runs an op at once for the local voice grammar. ok is false when VS Code is not
// what the user is looking at.
func (c *Code) Quick(ctx context.Context, w apps.Window, req map[string]any) (ok bool, text string, err error) {
	if w == (apps.Window{}) || !isCode(w) {
		return false, "", nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	where, _, err := c.pick(ctx, w)
	if err != nil {
		return false, "", nil
	}
	c.last = where
	r, err := c.call(ctx, where, req)
	if err == nil && r.Error != "" {
		err = errors.New(r.Error)
	}
	if err != nil {
		return true, "", err
	}
	return true, r.Text, nil
}

func (c *Code) Words() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.words
}

func (c *Code) Do(ctx context.Context, input json.RawMessage) (string, error) {
	var a struct {
		Op, Path, Query, Name string
		Text                  *string
		Line                  int
		From                  int  `json:"from_line"`
		To                    *int `json:"to_line"`
	}
	if err := json.Unmarshal(input, &a); err != nil {
		return "", err
	}
	if a.Op == "terminal" || a.Op == "confirm" { // an extension from before may still have them
		return "", errors.New("commands go through the tool run, not through VS Code's terminal")
	}
	req := map[string]any{"op": a.Op, "path": a.Path, "query": a.Query, "name": a.Name}
	if a.Text != nil {
		req["text"] = *a.Text
	}
	if a.Line > 0 {
		req["line"] = a.Line
	}
	if a.From > 0 {
		req["from"] = a.From
	}
	if a.To != nil {
		req["to"] = *a.To
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// Actions follow a look, so the window is known; asking again would only cost time.
	where := c.last
	if where == "" || c.conns[where] == nil {
		var err error
		if where, _, err = c.pick(ctx, c.front); err != nil {
			return "", err
		}
	}
	c.last = where
	r, err := c.call(ctx, where, req)
	if err != nil {
		return "", err
	}
	c.words = r.Context.Names
	if r.Error != "" {
		return "", errors.New(r.Error)
	}
	return r.Text, nil
}
