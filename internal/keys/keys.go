// Package keys reads key combinations such as "ctrl+shift+t". Keys are numbered as Linux
// does (evdev), after their place on a US keyboard; a platform translates if it must.
package keys

import (
	"fmt"
	"strings"
)

// Modifiers, as a mask.
const (
	Shift = 1
	Ctrl  = 4
	Alt   = 8
	Super = 64
)

// Combo is a parsed "ctrl+shift+t".
type Combo struct {
	Mods uint32
	Code uint32 // 0 when only modifiers were named
}

func ParseCombo(s string) (Combo, error) {
	var c Combo
	parts := strings.Split(s, "+")
	if strings.HasSuffix(s, "+") { // "ctrl++" or "+"
		parts = append(strings.Split(strings.TrimRight(s, "+"), "+"), "plus")
	}
	for i, p := range parts {
		if p == "" {
			continue
		}
		if m, ok := modNames[strings.ToLower(p)]; ok {
			c.Mods |= m
			if i == len(parts)-1 {
				c.Code = modCodes[m]
			}
			continue
		}
		if i != len(parts)-1 {
			return c, fmt.Errorf("unknown modifier %q in %q", p, s)
		}
		if code, ok := keyNames[strings.ToLower(p)]; ok {
			c.Code = code
			continue
		}
		r := []rune(p)
		k, ok := US[r[0]]
		if len(r) != 1 || !ok {
			return c, fmt.Errorf("unknown key %q", p)
		}
		c.Code = k.Code
		// "ctrl+T" means ctrl+t; symbols such as "?" do need their shift.
		if k.Shift && !(r[0] >= 'A' && r[0] <= 'Z' && c.Mods != 0) {
			c.Mods |= Shift
		}
	}
	return c, nil
}

// ParseMods parses modifiers alone, as used by clicks and scrolls.
func ParseMods(s string) (uint32, error) {
	var m uint32
	for _, p := range strings.Split(s, "+") {
		if p == "" {
			continue
		}
		v, ok := modNames[strings.ToLower(p)]
		if !ok {
			return 0, fmt.Errorf("unknown modifier %q", p)
		}
		m |= v
	}
	return m, nil
}

// Mouse buttons.
const (
	Left   = 0x110
	Right  = 0x111
	Middle = 0x112
)

// Label writes a combination the way it is printed on keys: "ctrl+alt+enter" becomes
// "Ctrl+Alt+Enter".
func Label(s string) string {
	parts := strings.Split(s, "+")
	for i, p := range parts {
		if p != "" {
			parts[i] = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
		}
	}
	return strings.Join(parts, "+")
}
