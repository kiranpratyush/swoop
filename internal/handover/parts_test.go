package handover

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"swoop/internal/agents"
	"swoop/internal/plugin"
	"swoop/internal/screen"
	"swoop/internal/tool"
)

const answer = "It has two states.\n\n```mermaid\nflowchart TD\n A -->|\"x\"| B\n```\n\n**How it runs.** Once.\n\n````markdown\n# Doc\n```sh\nls\n```\n````\n"

func TestParts(t *testing.T) {
	all := parts(answer)
	var kinds []string
	for _, p := range all {
		kinds = append(kinds, p.Kind)
	}
	if strings.Join(kinds, " ") != "text mermaid text markdown" {
		t.Fatal(kinds)
	}
	if all[1].Text != "```mermaid\nflowchart TD\n A -->|\"x\"| B\n```" || all[1].Body != "flowchart TD\n A -->|\"x\"| B" {
		t.Errorf("%q", all[1])
	}
	if all[3].Body != "# Doc\n```sh\nls\n```" {
		t.Errorf("a fence within a fence: %q", all[3].Body)
	}
	if p := parts("a\n```go\nx"); len(p) != 2 || p[1].Body != "x" {
		t.Errorf("a fence that is not closed: %q", p)
	}
	if p := parts("only `words`"); len(p) != 1 || p[0].Kind != "text" {
		t.Errorf("%q", p)
	}
}

func TestQuote(t *testing.T) {
	done := make(chan struct{})
	close(done)
	p := &Plugin{jobs: []*Job{{ID: 1, Reply: answer, done: done}, {ID: 2, done: make(chan struct{})}, {ID: 3, Err: errStopped, done: done}}}
	for ref, want := range map[string]string{
		"job 1": strings.TrimSpace(answer), "job 1 part 1": "It has two states.", "job 1 part 2 inside": "flowchart TD\n A -->|\"x\"| B",
	} {
		if got, err := p.Quote(ref); err != nil || got != want {
			t.Errorf("%s: %q %v", ref, got, err)
		}
	}
	for _, bad := range []string{"job 0", "job 1 part 0", "job 1 part 9", "job 2", "job 3", "job 4"} {
		if s, err := p.Quote(bad); err == nil {
			t.Errorf("%s: %q", bad, s)
		}
	}
	long := Job{ID: 1, Agent: "Copilot", Reply: "Short.\n\n```mermaid\n" + strings.Repeat("A --> B\n", 500) + "```", done: done}
	s := long.Handed()
	if len(s) > 1500 || !strings.Contains(s, "2. mermaid, 500 lines") || !strings.Contains(s, "{{job 1 part 1}}") {
		t.Errorf("%d letters: %s", len(s), s)
	}
	if s = (Job{ID: 1, Reply: "42", done: done}).Handed(); !strings.Contains(s, "<answer>\n42\n</answer>") {
		t.Error("a short answer is not shown:", s)
	}
}

// sight is a desktop with a picture and two windows.
type sight struct{ plugin.Host }

func (sight) Windows() []string { return []string{"main.go - shop", "Mail"} }
func (sight) Size() (int, int)  { return 32, 32 }
func (sight) Grab(context.Context) (*screen.Frame, error) {
	return &screen.Frame{W: 32, H: 32, Stride: 128, Pix: make([]byte, 32*128)}, nil
}

// The agent gets what it cannot know: the user's words, the screen if that matters, what its
// answer is for, and that it has to find the project.
func TestBriefing(t *testing.T) {
	p := fake(t, everyone...)
	home := folder(t)
	t.Setenv("HOME", home)
	for _, w := range []string{"one", "two", "draw how   the shop works", "in my note"} {
		p.Heard(w)
	}
	use1 := p.Tools(sight{})[0]
	for _, name := range everyone {
		in := input{Agent: name, Task: "look", Then: "put the diagram in the note", Screen: true}
		raw, _ := json.Marshal(in)
		r, err := tool.TraitsOf(use1).Ask(raw)
		if err != nil || !strings.Contains(r.Title, "picture of your screen") || !strings.HasPrefix(r.Place, home) || !strings.Contains(r.Place, "looks for the project") {
			t.Fatal(name, r, err)
		}
		if _, err := use1.Do(context.Background(), raw); err != nil {
			t.Fatal(name, err)
		}
		got := read(t, home, "prompt")
		for _, want := range []string{"draw how the shop works", "in my note", "main.go - shop", "put the diagram in the note", "Find it first", "image/jpeg"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s was not told %q: %s", name, want, got)
			}
		}
		if strings.Contains(got, "- one") {
			t.Error("it was told old things")
		}
	}
	if _, err := use(p, input{Agent: "claude", Task: "look", Folder: folder(t)}); err != nil {
		t.Fatal(err)
	}
}

func TestRoaming(t *testing.T) {
	here := agent{kind: kind{name: "copilot"}, name: "copilot"}
	wsl := agent{kind: kind{name: "copilot"}, name: "copilot-wsl", at: agents.Agent{WSL: true}}
	claude := agent{kind: kind{name: "claude"}, name: "claude"}
	for _, x := range [][2]string{{"", "claude"}, {"copilot", "copilot-wsl"}, {"copilot-wsl", "copilot-wsl"}, {"claude", "claude"}} {
		if a, err := roaming([]agent{claude, here, wsl}, x[0]); err != nil || a.name != x[1] {
			t.Error(x, a.name, err)
		}
	}
	if _, err := roaming([]agent{here}, "agy"); err == nil {
		t.Error("an agent that is not there")
	}
}
