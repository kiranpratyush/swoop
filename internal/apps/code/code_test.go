//go:build linux

package code

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"swoop/internal/apps"
)

// bridge stands in for the extension in one window, and notes what it is asked to do.
func bridge(t *testing.T, dir, name string, s state) *[]string {
	l, err := net.Listen("unix", filepath.Join(dir, name+".sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var did []string
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				for in := bufio.NewScanner(c); in.Scan(); {
					var q struct{ Op string }
					if json.Unmarshal(in.Bytes(), &q); q.Op != "context" {
						did = append(did, q.Op)
					}
					b, _ := json.Marshal(response{Text: "done", Context: s})
					c.Write(append(b, '\n'))
				}
			}()
		}
	}()
	return &did
}

func TestWindowInFront(t *testing.T) {
	ctx := context.Background()
	c := New()
	c.Dir = t.TempDir()
	defer c.Close()
	swoop := bridge(t, c.Dir, "1", state{Folders: []string{"/p/swoop"}, File: "main.go", At: 9})
	in := func(title string) apps.Window { return apps.Window{Class: "com.microsoft.VSCode", Title: title} }
	write := json.RawMessage(`{"op":"create","path":"main.go","text":"x"}`)

	if s := c.Describe(ctx, in("● main.go - swoop - Visual Studio Code")); !strings.Contains(s, "/p/swoop") {
		t.Errorf("its own title: %q", s)
	}
	// A window without the bridge, though its file is called the same.
	if s := c.Describe(ctx, in("main.go - dancer - Visual Studio Code")); s != "" {
		t.Errorf("took another window for the one in front: %q", s)
	}
	if _, err := c.Do(ctx, write); err == nil || len(*swoop) != 0 {
		t.Errorf("wrote into another window: %v %v", err, *swoop)
	}
	dancer := bridge(t, c.Dir, "2", state{Folders: []string{"/p/dancer"}, File: "main.go"}) // now it has started
	if _, err := c.Do(ctx, write); err != nil || len(*dancer) != 1 || len(*swoop) != 0 {
		t.Errorf("%v, dancer %v, swoop %v", err, *dancer, *swoop)
	}
	// With another program in front it goes on where it was.
	c.Describe(ctx, apps.Window{Class: "brave", Title: "x"})
	if _, err := c.Do(ctx, write); err != nil || len(*dancer) != 2 {
		t.Errorf("%v %v", err, *dancer)
	}
}
