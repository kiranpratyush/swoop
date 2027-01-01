// Package servers makes plugins of other programs that offer tools over the Model Context
// Protocol: a notebook, a calendar, an issue tracker. A new one takes a few lines of settings
// and no code.
//
// They cost nothing until they are used. A model is told in one line that a program is there;
// how its tools work it learns when the program comes to the front, or when it first asks. Nor
// is the program started or connected to before that, and it is let go of when it is idle.
package servers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"swoop/internal/dirs"
)

// Settings is how to reach a server, written as other agents write it, and what swoop makes
// of it.
type Settings struct {
	// A program to start,
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	// or one that runs somewhere already. ${NAME} in Env and Headers is taken from the
	// environment, so that no secret has to be in the file.
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`

	// About is the one line a model always sees.
	About string `json:"about"`
	// Guide explains the tools, in place of what the server says of them itself.
	Guide string `json:"guide"`
	// Tools are those to offer. Empty for all.
	Tools []string `json:"tools"`
	// Allow are those that may be used without asking the user. "*" for all.
	Allow []string `json:"allow"`
	// Window is parts of the class or title of the windows that belong to it, and Context a
	// resource that says what they show: as text, or as JSON with text, and words for speech
	// recognition to expect.
	Window  []string `json:"window"`
	Context string   `json:"context"`
	// Timeout is how long a tool may take, such as "30s".
	Timeout string `json:"timeout"`
	Off     bool   `json:"off"`
}

// Path is where the settings are.
func Path() string { return filepath.Join(dirs.Config(), "swoop", "mcp.json") }

var plain = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)

// Load reads the settings. What is not in them is not used. A missing file is fine; a mistake
// in it is not.
func Load(path string) ([]*Server, error) {
	var file struct {
		Servers map[string]Settings `json:"mcpServers"`
	}
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &file)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []*Server
	for _, name := range slices.Sorted(maps.Keys(file.Servers)) { // always in the same order, or the prompt is not cached
		s := file.Servers[name]
		if s.Off {
			continue
		}
		v, err := New(name, s)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", path, name, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// New is the server called name. Nothing is started yet.
func New(name string, s Settings) (*Server, error) {
	if !plain.MatchString(name) {
		return nil, errors.New("a name has only small letters, digits and _")
	}
	if (s.Command == "") == (s.URL == "") {
		return nil, errors.New("it needs either a command or a url")
	}
	v := &Server{name: name, set: s, limit: 2 * time.Minute, idle: idle}
	if s.Timeout != "" {
		d, err := time.ParseDuration(s.Timeout)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("%q is no timeout; write it like 30s", s.Timeout)
		}
		v.limit = d
	}
	return v, nil
}
