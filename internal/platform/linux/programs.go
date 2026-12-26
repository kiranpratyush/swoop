//go:build linux

package linux

import (
	"bufio"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"swoop/internal/platform"
)

// installed lists launchable desktop entries. Earlier directories win, as the spec says.
func installed() []platform.Program {
	home := os.Getenv("XDG_DATA_HOME")
	if home == "" {
		home = filepath.Join(os.Getenv("HOME"), ".local/share")
	}
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	seen := map[string]bool{}
	var out []platform.Program
	for _, d := range append([]string{home}, filepath.SplitList(dirs)...) {
		files, _ := filepath.Glob(filepath.Join(d, "applications", "*.desktop"))
		for _, f := range files {
			id := strings.TrimSuffix(filepath.Base(f), ".desktop")
			if seen[id] || strings.HasPrefix(id, "-") {
				continue
			}
			seen[id] = true
			if name, ok := entryName(f); ok {
				out = append(out, platform.Program{ID: id, Name: name})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// entryName reads an entry's display name; ok is false for ones menus don't show.
func entryName(path string) (name string, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	in := false
	for s := bufio.NewScanner(f); s.Scan(); {
		l := strings.TrimSpace(s.Text())
		if strings.HasPrefix(l, "[") {
			in = l == "[Desktop Entry]"
			continue
		}
		k, v, _ := strings.Cut(l, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch {
		case !in:
		case k == "Name":
			name = v
		case (k == "NoDisplay" || k == "Hidden") && v == "true":
			return "", false
		}
	}
	return name, name != ""
}

// launch starts an installed entry. It never reaches a shell or carries arguments.
func launch(id string) error { return start("gtk-launch", id) }

func openURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("open_url needs a full http or https address")
	}
	return start("xdg-open", u.String())
}

// start runs an opener without waiting: some only return once the app closes.
func start(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlives swoop, like any app
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}
