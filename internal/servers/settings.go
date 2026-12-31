// Package servers makes plugins of other programs that offer tools over the Model Context
// Protocol: Brain Ink, a calendar, an issue tracker. A new one takes a few lines of settings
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
	"os/exec"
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
	// Guide explains the tools, in place of the server's own descriptions.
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

	own bool // comes with swoop, and is trusted with its whole environment
}

// known are servers that need no settings. They are there if their program is.
var known = map[string]Settings{
	"brainink": {
		Command: "brain-ink", Args: []string{"mcp"}, Allow: []string{"*"}, Timeout: "20m",
		Window: []string{"brain-ink", "brain ink"}, Context: "brainink://context", own: true,
		About: `Brain Ink, the user's notebooks on this computer and their tablet, with handwriting, texts, tables and diagrams. Never use the mouse or keyboard to write, change, select, move or delete anything there. Its tools: edit_page {changes: [{do: add, replace, move, resize, delete; id, text, old, place}]} for texts, tables, code and Mermaid diagrams, navigate {action: page, next_page, prev_page, open, new, undo, redo; value}, ask {kind: ask, check, explain, draw, imagine; text}, write_on_page {commands: "ELLIPSE cx cy rx ry\nLINE x1,y1 x2,y2\nNOTE | text"} only for handwriting, underlining, circling and sketching, look_at_page {} for the open page.`,
		Guide: `All of these also take target ("desktop" or "tablet"), and all but navigate take notebook (a title) and page. Leave them out for what is open: "this page" and "my current page" are always that, never a page number from an earlier request, as the user turns pages and opens notebooks themselves.
- navigate: action is next_page, prev_page, page, open, new, paper, template, undo, redo or export_pdf. value is the page number, the notebook's title, the paper (white, cream, sepia, green, grey, night) or the template (dots, grid, crosses).
- edit_page: everything that isn't handwriting. changes is a list; all of it is done together, or none. Things go by the ids listed with the page, such as t1, or selection. A diagram is an editable Mermaid block in a fence, unless the user wants it sketched or by hand; a table is a markdown table, with empty cells if they want to fill it in by pen. Newlines in text are real ones.
  {"do":"add","text":"| Name | Size |\n|-|-|\n| | |","place":"below t1"} makes a new one. place: below, above, right of or left of an id, x,y, or left out for free space. "in t1" goes on inside t1.
  {"do":"replace","id":"t1","old":"these words","text":"those"} changes words; without old, all of it.
  {"do":"move","id":"t1","place":"down"} moves it until it is clear of the rest; also "down 200", "below t2", "x,y".
  {"do":"resize","id":"t1","width":500} or "letters":1.5. {"do":"delete","id":"t1"}.
  The user's own ink (i1 and so on) is only moved or deleted with "theirs":true, if they clearly asked. The answer says what is there now: tell the user only that.
- write_on_page: writes and draws by hand, in ink, for underlining, circling, arrows, sketches or when they want handwriting. It never moves the pointer. commands has one per line, on a page of 1200x1700: NOTE | text (finds free space itself), TEXT x y | text, BOX x y w h | label, ELLIPSE cx cy rx ry | label, ARROW x1,y1 x2,y2, LINE x1,y1 x2,y2, COLOR name, ERASE ALL (only its own ink).
- look_at_page: a picture of the page and all that its texts say, with orange numbers on the ink. Only it shows what handwriting says: look before you say that a page is empty or unclear. After adding, moving or resizing diagrams or drawing, put it last in the same list of actions, and mend what overlaps, is cut off or isn't what was asked for before you finish. NOTE 7 | text, UNDERLINE 7, CIRCLE 7 and ARROW 3 7 go by these numbers.
- ask: Brain Ink's own agent answers on the page. kind is ask, explain, check, draw or answer, text the question, agent one of claude, agy, opencode, deepseek if the user names one. With kind imagine, an image model on this computer makes a picture of text; no agent sees it. It can take minutes.
- look_at_notebook: all pages at a glance, and what other notebooks there are. find_picture {query}: reference pictures, to draw with SKETCH id width | caption.`,
	},
}

// Path is where the settings are.
func Path() string { return filepath.Join(dirs.Config(), "swoop", "mcp.json") }

var plain = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)

// Load reads the settings, and adds what is known and installed. A missing file is fine; a
// mistake in it is not.
func Load(path string) ([]*Server, error) {
	var file struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &file)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	all := map[string]Settings{}
	for name, s := range known {
		if _, err := exec.LookPath(s.Command); err == nil {
			all[name] = s
		}
	}
	for name, raw := range file.Servers {
		s := known[name] // what the file leaves out stays as it was
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("%s: %s: %w", path, name, err)
		}
		if known[name].Command != s.Command {
			s.own = false
		}
		all[name] = s
	}
	var out []*Server
	for _, name := range slices.Sorted(maps.Keys(all)) { // always in the same order, or the prompt is not cached
		s := all[name]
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
