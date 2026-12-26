// Package tool is what stands between a model and the world: tools it can use, and an Env,
// the place where it uses them. A model knows nothing else of where it works, so the same
// models and the same loop run a Linux desktop, a Windows one, or something that is not a
// desktop at all (see package sim).
package tool

import (
	"context"
	"encoding/json"
	"time"
)

// Tool is one thing a model can do.
type Tool interface {
	Name() string
	// About is one line on what it does. Hint is what a model should know beyond that; it
	// goes into the instructions and may be empty.
	About() string
	Hint() string
	// Inputs lists the arguments as JSON schema properties. Required names those that must
	// be given.
	Inputs() map[string]any
	Required() []string
	Do(ctx context.Context, input json.RawMessage) (Result, error)
}

// Result is what came of an action. Image is a JPEG, where that is the point of it.
type Result struct {
	Text  string
	Image []byte
}

// OK is the result of an action that has nothing to say.
var OK = Result{Text: "OK"}

// Seen is what there is to see, after some actions or before the first.
type Seen struct {
	JPEG    []byte // nil if words say it all
	Note    string
	Settle  time.Duration // how long it took to come to rest
	Encode  time.Duration
	Changed bool
	Told    bool // the note has words from the planner or the user
}

// Env is a place where a model works.
type Env interface {
	// About tells the model where it is and what holds there, as lines of a list.
	About() string
	Tools() []Tool
	// Do performs one action by the name of its tool, and Did notes how it went.
	Do(ctx context.Context, name string, input json.RawMessage) (Result, error)
	Did(name string, input json.RawMessage, err error)
	// Enter is called when the model gets something to work on, Leave when it is through.
	Enter()
	Leave()
	// Observe reports what there is to see. acted says that something was done since the
	// last time, and look that the model wants a picture rather than words.
	Observe(ctx context.Context, acted, look bool) (*Seen, error)
	// Settle waits until the named action, just done, has had its effect, if the next one
	// could depend on it.
	Settle(ctx context.Context, after string)
	// Interrupted returns an error if the user has taken over.
	Interrupted() error
}

type function struct {
	name, about, hint string
	inputs            map[string]any
	required          []string
	do                func(context.Context, json.RawMessage) (Result, error)
}

func (f *function) Name() string           { return f.name }
func (f *function) About() string          { return f.about }
func (f *function) Hint() string           { return f.hint }
func (f *function) Inputs() map[string]any { return f.inputs }
func (f *function) Required() []string     { return f.required }
func (f *function) Do(ctx context.Context, in json.RawMessage) (Result, error) {
	return f.do(ctx, in)
}

// Input is one argument of a tool. A name that ends in ? may be left out.
type Input struct {
	Name   string
	Schema map[string]any
}

// New makes a tool of a function whose arguments are decoded into A.
func New[A any](name, about, hint string, do func(context.Context, A) (Result, error), inputs ...Input) Tool {
	f := &function{name: name, about: about, hint: hint, inputs: map[string]any{}}
	for _, in := range inputs {
		n := in.Name
		if k := len(n) - 1; n[k] == '?' {
			n = n[:k]
		} else {
			f.required = append(f.required, n)
		}
		f.inputs[n] = in.Schema
	}
	f.do = func(ctx context.Context, raw json.RawMessage) (Result, error) {
		var a A
		if err := json.Unmarshal(raw, &a); err != nil {
			return Result{}, err
		}
		return do(ctx, a)
	}
	return f
}

func field(name, kind, about string) Input {
	return Input{name, map[string]any{"type": kind, "description": about}}
}
func Str(name, about string) Input  { return field(name, "string", about) }
func Int(name, about string) Input  { return field(name, "integer", about) }
func Bool(name, about string) Input { return field(name, "boolean", about) }
func Num(name, about string) Input  { return field(name, "number", about) }
func OneOf(name, about string, values ...string) Input {
	return Input{name, map[string]any{"type": "string", "description": about, "enum": values}}
}

// Ints is a list of whole numbers, such as a place on the screen.
func Ints(name, about string) Input {
	return Input{name, map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": about}}
}

// Find returns the tool with that name, or nil.
func Find(in []Tool, name string) Tool {
	for _, t := range in {
		if t.Name() == name {
			return t
		}
	}
	return nil
}
