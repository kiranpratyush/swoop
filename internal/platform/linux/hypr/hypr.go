//go:build linux

// Package hypr talks to Hyprland's IPC socket directly. A nil *Client is valid and
// means "some other compositor": every method degrades to a no-op.
package hypr

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Client struct{ path string }

func Connect() *Client {
	sig := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if sig == "" {
		return nil
	}
	return &Client{filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "hypr", sig, ".socket.sock")}
}

func (c *Client) call(cmd string) ([]byte, error) {
	s, err := net.DialTimeout("unix", c.path, time.Second)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	s.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(s, cmd); err != nil {
		return nil, err
	}
	return io.ReadAll(s)
}

type Window struct {
	Address string `json:"address"`
	Class   string `json:"class"`
	PID     int    `json:"pid"`
	Title   string `json:"title"`
	Mapped  bool   `json:"mapped"`
	Monitor int    `json:"monitor"`
	Focus   int    `json:"focusHistoryID"`
	At      [2]int `json:"at"`
	Size    [2]int `json:"size"`
	// Fullscreen is 0 for none, else maximised or fullscreen.
	Fullscreen int       `json:"fullscreen"`
	Workspace  Workspace `json:"workspace"`
	Tags       []string  `json:"tags"`
}

type Workspace struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type Monitor struct {
	ID            int       `json:"id"`
	Name          string    `json:"name"`
	Focused       bool      `json:"focused"`
	Width, Height int       // physical pixels
	X, Y          int       // logical position
	Scale         float64   `json:"scale"`
	Active        Workspace `json:"activeWorkspace"`
}

func (c *Client) Monitors() ([]Monitor, error) {
	if c == nil {
		return nil, nil
	}
	b, err := c.call("j/monitors")
	if err != nil {
		return nil, err
	}
	var ms []Monitor
	return ms, json.Unmarshal(b, &ms)
}

func (c *Client) Windows() ([]Window, error) {
	if c == nil {
		return nil, nil
	}
	b, err := c.call("j/clients")
	if err != nil {
		return nil, err
	}
	var all []Window
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	ws := all[:0]
	for _, w := range all {
		if w.Mapped {
			ws = append(ws, w)
		}
	}
	sort.Slice(ws, func(i, j int) bool { return ws[i].Focus < ws[j].Focus })
	return ws, nil
}

// Focus raises a window by address, but only one that exists: the address comes
// from the model and is spliced into a compositor command.
func (c *Client) Focus(addr string) error {
	if c == nil {
		return errors.New("focus_window needs Hyprland")
	}
	ws, err := c.Windows()
	if err != nil {
		return err
	}
	for _, w := range ws {
		if w.Address == addr {
			return c.dispatch(fmt.Sprintf(`hl.dsp.focus({ window = "address:%s" })`, addr), "focuswindow address:"+addr)
		}
	}
	return fmt.Errorf("no window with id %q", addr)
}

// FocusedOutput is the name of the monitor that has focus.
func (c *Client) FocusedOutput() string {
	ms, _ := c.Monitors()
	for _, m := range ms {
		if m.Focused {
			return m.Name
		}
	}
	return ""
}

func (c *Client) Cursor() (x, y int, ok bool) {
	if c == nil {
		return 0, 0, false
	}
	b, err := c.call("j/cursorpos")
	var p struct{ X, Y int }
	if err != nil || json.Unmarshal(b, &p) != nil {
		return 0, 0, false
	}
	return p.X, p.Y, true
}

// Lua runs one hl.dsp expression. Callers build it only from checked values.
func (c *Client) Lua(expr string) error {
	if c == nil {
		return errors.New("this needs Hyprland")
	}
	b, err := c.call("dispatch " + expr)
	if err == nil && strings.TrimSpace(string(b)) != "ok" {
		err = fmt.Errorf("hyprland: %s", strings.TrimSpace(string(b)))
	}
	return err
}

// dispatch tries the Lua syntax of current Hyprland, then the older one.
func (c *Client) dispatch(lua, legacy string) error {
	b, err := c.call("dispatch " + lua)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(b)) == "ok" {
		return nil
	}
	b2, err := c.call("dispatch " + legacy)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(b2)) != "ok" {
		return fmt.Errorf("hyprland: %s", strings.TrimSpace(string(b)))
	}
	return nil
}
