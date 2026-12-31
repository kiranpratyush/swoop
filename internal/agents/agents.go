// Package agents knows how the programs are started that run models or take work, such as
// Claude Code or Copilot. All of it comes from the settings, as lines like
//
//	agent.copilot = C:\Users\me\AppData\Roaming\npm\copilot.cmd
//	agent.copilot-wsl = wsl: ~/.local/bin/copilot
//
// None is ever searched for, so that it is always plain which one runs.
package agents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Agent is a program, as the settings have it.
type Agent struct {
	Name string
	Path string
	Args []string // that always come first
	WSL  bool     // it is in WSL, and swoop on Windows
}

var (
	all  []Agent
	name = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
)

// Set takes in a setting, written as NAME=PATH ARGS. The last one of a name counts.
func Set(line string) error {
	n, command, ok := strings.Cut(line, "=")
	n, command = strings.TrimSpace(n), strings.TrimSpace(command)
	if !ok || !name.MatchString(n) {
		return errors.New("want agent.NAME = PATH, where NAME has only small letters, digits and -")
	}
	a := Agent{Name: n}
	if rest, ok := strings.CutPrefix(command, "wsl:"); ok {
		if runtime.GOOS != "windows" {
			return fmt.Errorf("agent.%s: wsl: is only for swoop on Windows; give the path alone", n)
		}
		a.WSL, command = true, rest
	}
	words, err := split(command)
	if err != nil {
		return fmt.Errorf("agent.%s: %w", n, err)
	}
	if len(words) == 0 {
		return fmt.Errorf("agent.%s: the path of the program is missing", n)
	}
	a.Path, a.Args = words[0], words[1:]
	if a.WSL {
		if !strings.HasPrefix(a.Path, "/") && !strings.HasPrefix(a.Path, "~/") {
			return fmt.Errorf("agent.%s: wsl: needs a full path in WSL, such as /home/me/.local/bin/%s, not %q", n, n, a.Path)
		}
	} else {
		if rest, ok := strings.CutPrefix(a.Path, "~/"); ok {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			a.Path = filepath.Join(home, rest)
		}
		if !filepath.IsAbs(a.Path) {
			return fmt.Errorf("agent.%s: it needs the full path of the program, not %q", n, a.Path)
		}
	}
	if i := slices.IndexFunc(all, func(o Agent) bool { return o.Name == n }); i >= 0 {
		all[i] = a
	} else {
		all = append(all, a)
	}
	return nil
}

// split takes a line apart at its spaces, but for those in double quotes. A backslash means
// nothing, as paths on Windows are full of them.
func split(s string) (out []string, err error) {
	word, quoted, any := "", false, false
	for _, r := range s {
		switch {
		case r == '"':
			quoted, any = !quoted, true
		case (r == ' ' || r == '\t') && !quoted:
			if any {
				out = append(out, word)
			}
			word, any = "", false
		default:
			word, any = word+string(r), true
		}
	}
	if quoted {
		return nil, errors.New("a quote is not closed")
	}
	if any {
		out = append(out, word)
	}
	return out, nil
}

// All is every agent there is, in the order of the settings.
func All() []Agent { return slices.Clone(all) }

// Use replaces them all until it is undone. It is for tests.
func Use(with ...Agent) (undo func()) {
	old := all
	all = with
	return func() { all = old }
}

// Get is the agent with a name.
func Get(n string) (Agent, error) {
	for _, a := range all {
		if a.Name == n {
			return a, a.Check()
		}
	}
	return Agent{}, fmt.Errorf("the settings have no agent.%s, which says where that program is. Add it with: swoop setup", n)
}

// Check reports a program that is not where the settings say. For WSL that would take time;
// it shows when the program is started.
func (a Agent) Check() error {
	if a.WSL {
		return nil
	}
	if i, err := os.Stat(a.Path); err != nil || i.IsDir() {
		return fmt.Errorf("there is no program at %s, where agent.%s in the settings says it is", a.Path, a.Name)
	}
	return nil
}

// inside starts a program in WSL. One that nvm or npm has installed is a script for the node
// beside it, which is not found otherwise.
const inside = `p="${0/#\~\//$HOME/}"; [ -x "$p" ] || { echo "there is no program at $p in WSL" >&2; exit 127; }; PATH="$(dirname "$p"):$PATH" exec "$p" "$@"`

// Command is what starts the agent in a folder. The agent itself knows that folder as there.
func (a Agent) Command(folder string, args ...string) (c *exec.Cmd, there string) {
	args = append(slices.Clone(a.Args), args...)
	if !a.WSL {
		c = exec.Command(a.Path, args...)
		c.Dir = folder
		return c, folder
	}
	distro, there := Inside(folder)
	var with []string
	if distro != "" {
		with = []string{"-d", distro}
	}
	with = append(with, "--cd", there, "-e", "bash", "-lc", inside, a.Path)
	return exec.Command("wsl.exe", append(with, args...)...), there
}

var (
	share = regexp.MustCompile(`(?i)^\\\\(?:wsl\.localhost|wsl\$)\\([^\\]+)(.*)$`)
	drive = regexp.MustCompile(`^([a-zA-Z]):(\\.*)?$`)
)

// Inside is what WSL calls a folder of Windows, and the distribution that it belongs to, if
// it does to one.
func Inside(folder string) (distro, there string) {
	f := strings.ReplaceAll(folder, "/", `\`)
	slashes := func(s string) string { return path.Clean("/" + strings.ReplaceAll(s, `\`, "/")) }
	if m := share.FindStringSubmatch(f); m != nil {
		return m[1], slashes(m[2])
	}
	if m := drive.FindStringSubmatch(f); m != nil {
		return "", slashes("mnt/" + strings.ToLower(m[1]) + m[2])
	}
	return "", folder
}

var homes sync.Map // of agents, by what starts them

// Home is the user's home folder where the agent runs, by the name it has here.
func (a Agent) Home() (string, error) {
	if !a.WSL {
		return os.UserHomeDir()
	}
	if h, ok := homes.Load("wsl"); ok {
		return h.(string), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "wsl.exe", "-e", "sh", "-c", `wslpath -w "$HOME"`).Output()
	h := strings.TrimSpace(string(out))
	if err != nil || !share.MatchString(h) {
		return "", fmt.Errorf("WSL does not say where its home folder is (%q, %v)", h, err)
	}
	homes.Store("wsl", h)
	return h, nil
}

// Outside is what Windows calls a folder that was given as WSL knows it: /home/me/x, or
// /mnt/c/x. home is any folder in that WSL, by its name on Windows.
func Outside(home, folder string) string {
	if len(folder) >= 6 && strings.HasPrefix(folder, "/mnt/") && (len(folder) == 6 || folder[6] == '/') {
		return strings.ToUpper(folder[5:6]) + ":" + strings.ReplaceAll(folder[6:], "/", `\`) + map[bool]string{true: `\`}[len(folder) == 6]
	}
	m := share.FindStringSubmatch(home)
	if m == nil {
		return folder
	}
	return `\\wsl.localhost\` + m[1] + strings.ReplaceAll(path.Clean(folder), "/", `\`)
}
