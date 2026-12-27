// Package platform is what swoop needs of an operating system. Porting it means one more
// package that provides a Platform; nothing above this line knows which one it runs on.
package platform

import (
	"context"
	"errors"
	"image"
	"time"

	"swoop/internal/keys"
	"swoop/internal/screen"
	"swoop/internal/tool"
	"swoop/internal/ui"
)

// ErrUnsupported is returned for what a platform cannot do.
var ErrUnsupported = errors.New("this is not possible here")

type Platform interface {
	// About tells models where they are, as the end of "You operate the user's real".
	About() string

	// Monitors and Windows describe the desktop, windows most recently used first. Where a
	// platform cannot say, they are empty. Both use one system of coordinates.
	Monitors() []Monitor
	Windows() ([]Window, error)
	Cursor() (x, y int, ok bool)
	MoveCursor(x, y int)
	// Idle is how long ago mouse or keyboard were last used, by the user or by swoop. It is
	// not ok where a system does not tell.
	Idle() (ago time.Duration, ok bool)

	// Shell reports whether a command line runs inside a window, so that what is typed there
	// could be carried out. It is false where a system does not tell.
	Shell(w Window) bool

	// Display opens a monitor by name; an empty name is any.
	Display(monitor string) (Display, error)

	// Focus brings a window to the front, also out of hiding.
	Focus(id string) error
	FocusMonitor(name string) error
	// Arrange does one of Ops to a window. to is a monitor's name, the number of a
	// workspace, a direction, or a size as WxH, whichever the op needs.
	Arrange(ctx context.Context, w Window, op, to string) error
	Ops() []string
	// Workspace switches to a workspace: a number, next, previous or back.
	Workspace(to string) error

	Programs() []Program
	Launch(id string) error
	OpenURL(url string) error
	// Show opens a file in the program the user has for it.
	Show(file string) error
	// Browser is the name of the program that OpenURL uses, as the system has it; empty if
	// unknown.
	Browser() string

	// Status is what a screenshot shows badly or not at all: volume, battery and so on.
	Status() []string
	// Playing is the media that plays, in words; Media controls it.
	Playing() string
	Media(ctx context.Context, op string) (string, error)
	// Adjust sets the volume or the brightness ("volume", "brightness") to a percentage,
	// or changes it: up, down, mute.
	Adjust(ctx context.Context, what, to string) error

	// Tools are those that only this platform has. asked reports whether the user said one
	// of these words themselves lately, for tools that must not go by a model's word.
	Tools(asked func(words ...string) bool) []tool.Tool

	Panel() (ui.Screen, error)
	// Shortcuts makes keys work everywhere until the returned function is called. Pressing
	// them calls pressed, or sends the word to this process as package proc does. Those that
	// did not work are in failed, by their word: nothing is taken away from another program.
	Shortcuts(ss []Shortcut, pressed func(word string)) (failed map[string]error, release func())
	Close()
}

// Shortcut is a combination of keys that stands for a word of package proc.
type Shortcut struct {
	Word string
	Keys keys.Combo
}

// Ops on windows. A platform lists those it knows.
const (
	ToMonitor   = "to_monitor"
	ToWorkspace = "to_workspace"
	Swap        = "swap"
	Resize      = "resize"
	Fullscreen  = "fullscreen"
	Maximize    = "maximize"
	Restore     = "restore"
	Float       = "float"
	Tile        = "tile"
	Center      = "center"
	Minimize    = "minimize"
	Close       = "close"
)

type Monitor struct {
	Name      string
	Builtin   bool // the laptop's own
	Focused   bool
	At        image.Rectangle
	Workspace string // the one on show
}

type Window struct {
	ID        string
	Class     string // the program behind it
	PID       int    // its process; 0 if that is not known
	Title     string
	Monitor   string
	Workspace string
	At        image.Rectangle
	Focused   bool
	Minimized bool
	Full      bool // fills its monitor and hides the others there
}

// Program is something installed that can be launched.
type Program struct{ ID, Name string }

// Display is one monitor, with the user's mouse and keyboard on it. Buttons and keys are
// those of package keys.
type Display interface {
	screen.Source
	Name() string
	// Size is that of a picture, Units that in which the panel is drawn.
	Size() (w, h int)
	Units() (w, h int)

	// Move places the pointer at (x, y) in a w×h view of the monitor.
	Move(x, y, w, h int) error
	Button(button uint32, down bool) error
	// Wheel turns the wheel by one notch: 1 is down or right, -1 up or left.
	Wheel(step int, horizontal bool) error
	// Hold keeps exactly these modifiers down until the next call.
	Hold(mods uint32) error
	Key(code uint32, down bool) error
	Type(ctx context.Context, text string) error
	// Sync returns when everything before it has reached the system.
	Sync()
}

// Lender is a Display that can put text on the clipboard for pasting, where typing is slow.
type Lender interface {
	// Lend returns what gives the user's clipboard back. If it is not ok, nothing was changed.
	Lend(text string) (giveBack func(), ok bool)
}
