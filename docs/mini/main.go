// Mini is the smallest agent that shows how swoop works: a world, a few tools, a model and
// a loop. Its world is a to-do list in memory, so nothing can go wrong. See
// docs/ARCHITECTURE.md. It needs the claude CLI, signed in:
//
//	go run ./docs/mini "add milk and eggs, then tick off the milk"
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// 1. The world: what there is, and how it looks to a model.

type item struct {
	text string
	done bool
}

type world struct{ items []item }

func (w *world) look() string {
	if len(w.items) == 0 {
		return "The list is empty."
	}
	var s strings.Builder
	for i, it := range w.items {
		mark := " "
		if it.done {
			mark = "x"
		}
		fmt.Fprintf(&s, "%d. [%s] %s\n", i+1, mark, it.text)
	}
	return s.String()
}

// 2. The tools: the only things the model can do. It asks, this code acts.

type action struct {
	Tool   string `json:"tool"`
	Text   string `json:"text"`
	Number int    `json:"number"`
}

func (w *world) do(a action) error {
	switch a.Tool {
	case "add":
		w.items = append(w.items, item{text: a.Text})
		return nil
	case "tick":
		if a.Number < 1 || a.Number > len(w.items) {
			return fmt.Errorf("there is no item %d", a.Number)
		}
		w.items[a.Number-1].done = true
		return nil
	}
	return fmt.Errorf("there is no tool %q", a.Tool)
}

// 3. The model: text goes in, text comes out. It remembers nothing by itself.

const rules = `You look after a to-do list. Answer with JSON only, in one of two forms.
To act:    {"actions": [{"tool": "add", "text": "..."}, {"tool": "tick", "number": 1}]}
To finish: {"reply": "one short sentence for the user"}
Do everything that was asked and nothing else. After your actions you are shown the list again.`

type answer struct {
	Actions []action `json:"actions"`
	Reply   string   `json:"reply"`
}

type model func(prompt string) (string, error)

func claude(prompt string) (string, error) {
	c := exec.Command("claude", "-p", "--model", "claude-haiku-5-5", "--tools", "", "--system-prompt", rules)
	c.Stdin = strings.NewReader(prompt)
	c.Stderr = os.Stderr
	out, err := c.Output()
	return string(out), err
}

// read takes the JSON out of what the model said, which may have words around it.
func read(said string) (a answer, err error) {
	from, to := strings.Index(said, "{"), strings.LastIndex(said, "}")
	if from < 0 || to < from {
		return a, errors.New("that was not JSON")
	}
	return a, json.Unmarshal([]byte(said[from:to+1]), &a)
}

// 4. The loop: look, think, act, and look again, until the model has nothing left to do.

func run(w *world, think model, request string) (string, error) {
	story := "The user asks: " + request
	for turn := 1; turn <= 10; turn++ { // never without a limit
		said, err := think(story + "\n\nThe list now:\n" + w.look())
		if err != nil {
			return "", err
		}
		a, err := read(said)
		if err != nil {
			story += "\n\nYour last answer could not be read: " + err.Error()
			continue
		}
		if len(a.Actions) == 0 {
			return a.Reply, nil
		}
		for _, x := range a.Actions {
			err := w.do(x)
			fmt.Printf("turn %d: %+v error: %v\n", turn, x, err)
			story += fmt.Sprintf("\nYou did %+v, error: %v", x, err)
			if err != nil {
				break // what comes next may have relied on it
			}
		}
	}
	return "", errors.New("stopped after 10 turns")
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, `usage: go run ./docs/mini "add milk and eggs, then tick off the milk"`)
		os.Exit(2)
	}
	w := &world{}
	reply, err := run(w, claude, strings.Join(os.Args[1:], " "))
	if err != nil {
		fmt.Fprintln(os.Stderr, "mini:", err)
		os.Exit(1)
	}
	fmt.Printf("\n%s\n\n%s", reply, w.look())
}
