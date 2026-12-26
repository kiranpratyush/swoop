// Package apps lets swoop work with programs through their own interfaces. An app that
// can describe itself in text needs no screenshot, which is faster, cheaper and exact.
package apps

import (
	"context"
	"encoding/json"
)

// Window is the focused window, as far as the desktop can tell.
type Window struct{ Class, Title string }

type App interface {
	// Name is the name of the app's action.
	Name() string
	// Hint explains the action to the model, and Inputs lists its arguments as JSON
	// schema properties.
	Hint() string
	Inputs() map[string]any
	// Describe says what the app shows, if it is the focused one. An empty answer means
	// it is not, or cannot say. It must return quickly.
	Describe(ctx context.Context, w Window) string
	// Do performs one action.
	Do(ctx context.Context, input json.RawMessage) (string, error)
	// Words are names on show that speech recognition should expect.
	Words() []string
	// Private reports that a screenshot would show a password or similar.
	Private() bool
	Close()
}

func Str(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
func Int(d string) map[string]any { return map[string]any{"type": "integer", "description": d} }
