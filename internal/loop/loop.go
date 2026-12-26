// Package loop decides how models, the desktop and the user take turns. It knows nothing
// about any particular model, operating system or app: those come in through the
// interfaces below, so a better loop can replace this one without touching them, and a
// new system or model needs no change here.
package loop

import "context"

// Hands is a model that operates the desktop. Implementations keep the conversation
// between runs.
type Hands interface {
	// Run works on one instruction until the model replies without acting. Text
	// arriving on steer redirects it without losing context.
	Run(ctx context.Context, task string, steer <-chan string) (string, error)
	// Warm does whatever setup can be paid for before the first instruction.
	Warm(ctx context.Context) error
	Close()
}

// Mind is a model that only thinks: it is shown a view and answers in words.
// It remembers earlier questions. Ask returns as soon as ctx ends.
type Mind interface {
	Ask(ctx context.Context, question string, jpeg []byte) (string, error)
	Warm(ctx context.Context) error
	Close()
}

// View is what there is to see. JPEG is nil when an app described itself in the note.
type View struct {
	JPEG []byte
	Note string
}

// World is what a loop may ask of the place where the hands work.
type World interface {
	Begin()                                 // a new request starts
	Viewed() <-chan struct{}                // signals each time the hands have looked
	LastView() View                         // what they saw
	Look(ctx context.Context) (View, error) // a fresh look, leaving no trace
	Advise(string)                          // a note for the hands' next look
	Progress() (turns, still int)           // looks after acting; how many in a row changed nothing
	Journal() string                        // what was done for this request
	Deeds() []string                        // the same, as bare action names
	CheckTakeover() error                   // whether the user has taken the mouse
	DryRun() bool
	// Consult sets who answers when the hands ask for advice; nil for nobody.
	Consult(func(ctx context.Context, question string) (string, error))
}

// Redirected wraps words spoken over work in progress.
func Redirected(s string) string {
	return "(I interrupted you. Take this into account and keep to the goal from before, unless this replaces it.) " + s
}
