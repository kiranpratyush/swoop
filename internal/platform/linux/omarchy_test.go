//go:build linux

package linux

import (
	"slices"
	"strings"
	"testing"
)

func TestOmarchyAllowList(t *testing.T) {
	said := ""
	d := &omarchy{func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(said, w) })
	}}
	check := func(line string, want bool) {
		t.Helper()
		argv, err := fields(line)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.allowed(argv) == nil; got != want {
			t.Errorf("%q allowed=%v, want %v", line, got, want)
		}
	}
	check("theme set tokyo-night", true)
	check("audio output volume +5", true)
	for _, bad := range []string{"theme remove x", "theme install https://x", "network password wlan0", "network wifi password", "update",
		"reinstall", "launch terminal rm", "hyprland window close all", "theme settle", "restart app x", "reminders"} {
		check(bad, false)
	}
	check("system reboot", false)
	said = "okay, restart the laptop"
	check("system reboot", true)
	check("system shutdown", false)
}

func TestFields(t *testing.T) {
	got, err := fields(`reminder 15 "Pick up Jack's ; rm -rf $HOME"  x`)
	if want := []string{"reminder", "15", "Pick up Jack's ; rm -rf $HOME", "x"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%q %v", got, err)
	}
	if _, err := fields(`a "b`); err == nil {
		t.Error("unbalanced quote accepted")
	}
}
