//go:build linux

package hypr

import (
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"swoop/internal/keys"
)

// compositor answers as Hyprland does, and notes what it was asked.
func compositor(t *testing.T, answer func(string) string) (*Client, *[]string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var asked []string
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			b := make([]byte, 4096)
			n, _ := c.Read(b)
			asked = append(asked, string(b[:n]))
			io.WriteString(c, answer(string(b[:n])))
			c.Close()
		}
	}()
	return &Client{path}, &asked
}

const binds = `[{"modmask":12,"key":"space","keycode":0,"submap":"","description":"Dictate"},
{"modmask":12,"key":"","keycode":58,"submap":"","description":"By code"},
{"modmask":12,"key":"Return","keycode":0,"submap":"resize","description":"Elsewhere"},
{"modmask":12,"key":"BACKSPACE","keycode":0,"submap":"","description":"swoop: stop"}]`

func TestBind(t *testing.T) {
	for _, old := range []bool{false, true} { // Hyprland before it took Lua
		c, asked := compositor(t, func(s string) string {
			switch {
			case s == "j/binds":
				return binds
			case old && strings.HasPrefix(s, "eval"):
				return "unknown request"
			}
			return "ok"
		})
		bind := func(k, what string) error {
			x, err := keys.ParseCombo(k)
			if err != nil {
				t.Fatal(err)
			}
			return c.Bind(x, "swoop: "+what, "/home/o'hara/swoop", what)
		}
		for _, k := range []string{"ctrl+alt+space", "ctrl+alt+m"} { // 58 is m
			if err := bind(k, "type"); !errors.Is(err, ErrTaken) {
				t.Errorf("%s: %v", k, err)
			}
		}
		if err := bind("ctrl+alt+backspace", "stop"); err != nil || len(*asked) != 3 {
			t.Errorf("our own: %v, asked %q", err, *asked)
		}
		if err := bind("ctrl+alt+enter", "type"); err != nil {
			t.Error(err)
		}
		want := `eval hl.bind("CTRL + ALT + code:36", hl.dsp.exec_cmd("'/home/o'\\''hara/swoop' 'type'"), { description = "swoop: type" })`
		if old {
			want = `keyword bindd CTRL ALT,code:36,swoop: type,exec,'/home/o'\''hara/swoop' 'type'`
		}
		if got := (*asked)[len(*asked)-1]; got != want {
			t.Errorf("asked %s\nwant  %s", got, want)
		}
	}
}
