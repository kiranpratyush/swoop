//go:build linux

package linux

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"swoop/internal/ui"
)

// Look takes the user's font, and the colours of the theme where Omarchy has them.
func (*wayland) Look() (k ui.Look) {
	match := func(pattern string) string {
		out, _ := exec.Command("fc-match", "-f", "%{file}", pattern).Output()
		return string(out)
	}
	k.Font, k.Bold = match("sans"), match("sans:bold")
	name, err := exec.Command("omarchy", "theme", "current").Output()
	if err != nil {
		return k
	}
	dir, err := exec.Command("omarchy", "theme", "dir", strings.TrimSpace(string(name))).Output()
	if err != nil {
		return k
	}
	f, err := os.Open(filepath.Join(strings.TrimSpace(string(dir)), "colors.toml"))
	if err != nil {
		return k
	}
	defer f.Close()
	slots := map[string]*string{"background": &k.Back, "foreground": &k.Text, "dark_foreground": &k.Dim, "accent": &k.Accent, "green": &k.Good, "red": &k.Bad}
	for s := bufio.NewScanner(f); s.Scan(); {
		name, v, _ := strings.Cut(s.Text(), "=")
		if to := slots[strings.TrimSpace(name)]; to != nil {
			*to = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return k
}
