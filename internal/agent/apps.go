package agent

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

type app struct{ id, name string }

// installed lists launchable desktop entries. Earlier directories win, as the spec says.
func installed() []app {
	home := os.Getenv("XDG_DATA_HOME")
	if home == "" {
		home = filepath.Join(os.Getenv("HOME"), ".local/share")
	}
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	seen := map[string]bool{}
	var out []app
	for _, d := range append([]string{home}, filepath.SplitList(dirs)...) {
		files, _ := filepath.Glob(filepath.Join(d, "applications", "*.desktop"))
		for _, f := range files {
			id := strings.TrimSuffix(filepath.Base(f), ".desktop")
			if seen[id] || strings.HasPrefix(id, "-") {
				continue
			}
			seen[id] = true
			if name, ok := entryName(f); ok {
				out = append(out, app{id, name})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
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

// AppList tells the model what it can launch, so it does not have to guess names.
func AppList() string {
	var ids []string
	for i, a := range installed() {
		if i == 150 {
			break
		}
		s := a.id
		if !strings.Contains(strings.ToLower(a.id), strings.ToLower(a.name)) {
			s += " (" + a.name + ")"
		}
		ids = append(ids, s)
	}
	if len(ids) == 0 {
		return ""
	}
	return "\n- Installed apps, by launch_app name: " + strings.Join(ids, ", ") + "."
}

// launch starts an installed app by entry id or display name. Only something actually
// installed can match, and it never reaches a shell or carries arguments.
func launch(want string) error {
	want = strings.ToLower(strings.TrimSuffix(filepath.Base(want), ".desktop"))
	apps := installed()
	for _, match := range []func(app) bool{
		func(a app) bool { return strings.ToLower(a.id) == want },
		func(a app) bool { return strings.ToLower(a.name) == want },
	} {
		for _, a := range apps {
			if match(a) {
				return start("gtk-launch", a.id)
			}
		}
	}
	return fmt.Errorf("no installed app is called %q", want)
}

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

var nicknames = map[string]string{"vscode": "code", "visualstudiocode": "code", "vs": "code", "bravebrowser": "brave", "googlechrome": "chrome", "filemanager": "folio", "files": "folio"}

func bare(s string) string {
	s = strings.ToLower(s)
	s = s[strings.LastIndex(s, ".")+1:]
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '_' {
			return -1
		}
		return r
	}, s)
	if n := nicknames[s]; n != "" {
		s = n
	}
	if t := strings.TrimSuffix(s, "browser"); t != "" {
		s = t
	}
	return s
}

// Called finds what the user means by an app's name: a window that is open, by id, or
// else an installed app to launch. Only a full match counts.
func (d *Desktop) Called(name string) (window, app string) {
	want := bare(name)
	if want == "" {
		return "", ""
	}
	if ws, err := d.hypr.Windows(); err == nil {
		for _, w := range ws { // most recently used first
			if bare(w.Class) == want {
				return w.Address, ""
			}
		}
	}
	for _, a := range installed() {
		if bare(a.id) == want || bare(a.name) == want {
			return "", a.id
		}
	}
	return "", ""
}
