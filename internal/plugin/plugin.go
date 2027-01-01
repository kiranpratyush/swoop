// Package plugin is how tools are added to swoop. A plugin brings tools and, if it likes,
// words for what a program shows. It reaches the desktop only through a Host, which sees
// to it that the user keeps the upper hand; it knows nothing of models, of other plugins
// or of the operating system.
package plugin

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"swoop/internal/apps"
	"swoop/internal/screen"
	"swoop/internal/tool"
)

// Plugin is something that adds tools. What else it can do, it says by also being one of
// the types below.
type Plugin interface {
	// Name is how the settings call it.
	Name() string
	// Tools is called once, when swoop starts.
	Tools(Host) []tool.Tool
}

// Reader is a plugin that can say in words what a program shows, which spares a picture.
type Reader interface {
	// Describe is empty if the program is not the focused one. It must return quickly.
	Describe(ctx context.Context, w apps.Window) string
	// Words are names on show that speech recognition should expect.
	Words() []string
	// Private reports that a screenshot would show a password or similar.
	Private() bool
}

// Visual is a Reader that can say when words alone miss what matters on screen, such as a
// page with a large visible canvas.
type Visual interface{ Visual() bool }

// Loader is a Reader that knows in which windows a click or a key can bring another page.
type Loader interface{ Loads(apps.Window) bool }

// Teacher is a Reader with instructions too long to be given before they are needed. Teach
// is called when its program is in front, and is empty if a model had them lately.
type Teacher interface{ Teach() string }

// Stater is a plugin that has something to say about itself, such as that it cannot work now.
type Stater interface{ State() string }

// Keeper is a plugin that remembers something long, which a model can then write as
// {{kept}} in the input of any tool.
type Keeper interface{ Kept() string }

// Quoter is a plugin with texts that a model can name instead of copying them: {{job 1 part 2}}
// in the input of any tool stands for what Quote returns for "job 1 part 2".
type Quoter interface {
	Quote(ref string) (string, error)
}

// Starter is told when a model gets something to work on.
type Starter interface{ Start() }

// Host is the desktop, as far as plugins may use it. Places are those on the latest
// screenshot. Everything that is held down is let go of when work ends, however it ends.
type Host interface {
	// Size is that of the screenshots.
	Size() (w, h int)
	// Grab is what the screen shows now. The next one may use the same memory.
	Grab(ctx context.Context) (*screen.Frame, error)
	// Windows are the titles of those that can be seen, the one with the focus first.
	Windows() []string
	// Rest waits until the screen has come to rest.
	Rest(ctx context.Context, how screen.Settle) error
	// Bare counts changes right under the pointer too, which else pass for swoop's own.
	Bare()

	Click(at []int) error
	Press(ctx context.Context, combo string) error
	// Type types where the cursor is. seen is whether anything showed.
	Type(ctx context.Context, text string) (seen bool, err error)
	Pen() Pen
	// Watch notes where the pointer is. What it returns gives an error once the user has
	// moved it since.
	Watch() (taken func() error)
}

// Pen moves the pointer along lines, more finely than the screenshot has pixels.
type Pen interface {
	To(x, y float64) error
	Down(bool) error
	// Taken is an error if the pointer is not where To put it: the user has the mouse.
	Taken() error
	// Shown has swoop's own pointer, which the user sees, catch up.
	Shown()
	// Sync returns when everything before it has reached the system.
	Sync()
}

var (
	// Soon is Rest for what should show at once, Opening for a field or a dialog.
	Soon    = screen.Settle{Quiet: 30 * time.Millisecond, NoReact: 60 * time.Millisecond, Max: 300 * time.Millisecond}
	Opening = screen.Settle{Quiet: 120 * time.Millisecond, NoReact: 250 * time.Millisecond, Max: 900 * time.Millisecond}
)

// Without leaves out the plugins named in off, separated by commas.
func Without(all []Plugin, off string) ([]Plugin, error) {
	var names []string
	for _, p := range all {
		names = append(names, p.Name())
	}
	drop := strings.FieldsFunc(off, func(r rune) bool { return r == ',' || r == ' ' })
	for _, n := range drop {
		if !slices.Contains(names, n) {
			return nil, fmt.Errorf("there is no plugin %q; have %s", n, strings.Join(names, ", "))
		}
	}
	var on []Plugin
	for _, p := range all {
		if !slices.Contains(drop, p.Name()) {
			on = append(on, p)
		}
	}
	return on, nil
}

// OfApp makes a plugin of a program with an interface of its own.
func OfApp(a apps.App) Plugin { return program{a} }

type program struct{ apps.App }

func (p program) Tools(Host) []tool.Tool {
	var t tool.Traits
	if k, ok := p.App.(interface{ Traits() tool.Traits }); ok {
		t = k.Traits()
	}
	t.Quiet = true // it describes itself
	return []tool.Tool{tool.With(appTool{p.App}, t)}
}

func (p program) Kept() string {
	if k, ok := p.App.(Keeper); ok {
		return k.Kept()
	}
	return ""
}

func (p program) Visual() bool {
	if v, ok := p.App.(Visual); ok {
		return v.Visual()
	}
	return false
}

func (p program) Loads(w apps.Window) bool {
	l, ok := p.App.(Loader)
	return ok && l.Loads(w)
}

func (p program) State() string {
	if s, ok := p.App.(Stater); ok {
		return s.State()
	}
	return ""
}
