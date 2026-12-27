//go:build linux

package hypr

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"

	"swoop/internal/keys"
)

// Bound is a shortcut that Hyprland knows.
type Bound struct {
	Mods        uint32 `json:"modmask"`
	Key         string `json:"key"`
	Keycode     uint32 `json:"keycode"`
	Submap      string `json:"submap"`
	Description string `json:"description"`
}

// is reports whether a press of c sets it off.
func (b Bound) is(c keys.Combo) bool {
	if b.Submap != "" || b.Mods != c.Mods {
		return false
	}
	if b.Keycode != 0 {
		return b.Keycode == c.Code+8 // X11 counts from 8
	}
	k, err := keys.ParseCombo(b.Key)
	return err == nil && k.Code == c.Code
}

// ErrTaken means that a shortcut already does something else.
var ErrTaken = errors.New("taken")

// Bind has a shortcut run a command, unless it already does something. The description
// must be the same each time, as it tells swoop's own from the user's.
func (c *Client) Bind(k keys.Combo, description string, command ...string) error {
	if c == nil {
		return errors.New("this needs Hyprland")
	}
	b, err := c.call("j/binds")
	if err != nil {
		return err
	}
	var all []Bound
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	for _, x := range all {
		if x.is(k) {
			if x.Description == description { // left by a swoop that was killed
				return nil
			}
			return fmt.Errorf("%w by %q", ErrTaken, x.Description)
		}
	}
	line := ""
	for _, w := range command {
		line += " '" + strings.ReplaceAll(w, "'", `'\''`) + "'"
	}
	line = strings.TrimSpace(line)
	lua := fmt.Sprintf("hl.bind(%s, hl.dsp.exec_cmd(%s), { description = %s })", quote(combo(k, " + ")), quote(line), quote(description))
	return c.either("eval "+lua, fmt.Sprintf("keyword bindd %s,code:%d,%s,exec,%s", mods(k.Mods, " "), k.Code+8, description, line))
}

// Unbind takes a shortcut back.
func (c *Client) Unbind(k keys.Combo) error {
	if c == nil {
		return nil
	}
	return c.either(fmt.Sprintf("eval hl.unbind(%s)", quote(combo(k, " + "))), fmt.Sprintf("keyword unbind %s,code:%d", mods(k.Mods, " "), k.Code+8))
}

func (c *Client) either(commands ...string) (err error) {
	for _, s := range commands {
		var b []byte
		if b, err = c.call(s); err != nil {
			return err
		}
		if strings.TrimSpace(string(b)) == "ok" {
			return nil
		}
		err = fmt.Errorf("hyprland: %s", strings.TrimSpace(string(b)))
	}
	return err
}

func mods(m uint32, between string) string {
	var out []string
	for _, x := range []struct {
		bit  uint32
		name string
	}{{keys.Super, "SUPER"}, {keys.Ctrl, "CTRL"}, {keys.Alt, "ALT"}, {keys.Shift, "SHIFT"}} {
		if m&x.bit != 0 {
			out = append(out, x.name)
		}
	}
	return strings.Join(out, between)
}

func combo(k keys.Combo, between string) string {
	s := fmt.Sprintf("code:%d", k.Code+8)
	if m := mods(k.Mods, between); m != "" {
		s = m + between + s
	}
	return s
}

// quote writes a Lua string.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\x00", "").Replace(s) + `"`
}

// Reloaded calls f whenever Hyprland has read its settings again, which drops what was
// bound meanwhile. It ends with the returned function.
func (c *Client) Reloaded(f func()) (stop func()) {
	if c == nil {
		return func() {}
	}
	s, err := net.Dial("unix", filepath.Join(filepath.Dir(c.path), ".socket2.sock"))
	if err != nil {
		return func() {}
	}
	go func() {
		for l := bufio.NewScanner(s); l.Scan(); {
			if strings.HasPrefix(l.Text(), "configreloaded>>") {
				f()
			}
		}
	}()
	return func() { s.Close() }
}
