package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/coder/websocket"
)

// cdp is one DevTools protocol connection, kept open so the browser asks for
// permission once, not for every step.
type cdp struct {
	ws      *websocket.Conn
	mu      sync.Mutex
	next    int
	waiting map[int]chan reply
	events  func(session, method string, params json.RawMessage)
	done    chan struct{}
}

type reply struct {
	Result json.RawMessage
	Error  *struct{ Message string }
}

// address reads where a running browser listens. The file exists only while remote
// debugging is switched on.
func address(file string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	port, path, ok := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if !ok {
		return "", errors.New("unreadable DevToolsActivePort")
	}
	return "ws://127.0.0.1:" + strings.TrimSpace(port) + strings.TrimSpace(path), nil
}

func portFiles() []string {
	if f := os.Getenv("SWOOP_BROWSER"); f != "" {
		return []string{filepath.Join(f, "DevToolsActivePort")}
	}
	conf := os.Getenv("XDG_CONFIG_HOME")
	if conf == "" {
		conf = filepath.Join(os.Getenv("HOME"), ".config")
	}
	var out []string
	for _, d := range []string{"BraveSoftware/Brave-Browser", "google-chrome", "chromium", "microsoft-edge"} {
		out = append(out, filepath.Join(conf, d, "DevToolsActivePort"))
	}
	return out
}

func dial(ctx context.Context, url string) (*cdp, error) {
	ws, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(64 << 20)
	c := &cdp{ws: ws, waiting: map[int]chan reply{}, done: make(chan struct{})}
	return c, nil
}

func (c *cdp) read() {
	defer close(c.done)
	for {
		_, b, err := c.ws.Read(context.Background())
		if err != nil {
			return
		}
		var m struct {
			ID        int
			SessionID string `json:"sessionId"`
			Method    string
			Params    json.RawMessage
			reply
		}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if m.ID == 0 {
			c.events(m.SessionID, m.Method, m.Params)
			continue
		}
		c.mu.Lock()
		ch := c.waiting[m.ID]
		delete(c.waiting, m.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- m.reply
		}
	}
}

func (c *cdp) call(ctx context.Context, session, method string, params, out any) error {
	c.mu.Lock()
	c.next++
	id, ch := c.next, make(chan reply, 1)
	c.waiting[id] = ch
	c.mu.Unlock()
	if params == nil {
		params = struct{}{}
	}
	m := map[string]any{"id": id, "method": method, "params": params}
	if session != "" {
		m["sessionId"] = session
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
		return err
	}
	select {
	case r := <-ch:
		if r.Error != nil {
			return fmt.Errorf("%s: %s", method, r.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	case <-c.done:
		return errors.New("the browser closed the connection")
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}
