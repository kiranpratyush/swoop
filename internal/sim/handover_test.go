package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"swoop/internal/agents"
	"swoop/internal/handover"
	"swoop/internal/tool"
)

// The agent that SWOOP_MODEL runs on is found through SWOOP_AGENT, NAME=PATH.
func TestMain(m *testing.M) {
	if a := os.Getenv("SWOOP_AGENT"); a != "" {
		if err := agents.Set(a); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	os.Exit(m.Run())
}

// noted is a tool that is not carried out: what it was given is written down.
type noted struct {
	tool.Tool
	got *[]string
}

func (n noted) Do(_ context.Context, in json.RawMessage) (tool.Result, error) {
	*n.got = append(*n.got, string(in))
	return tool.Result{Text: "Job 1: Copilot (wsl) has started. Tell the user so and end here; the result comes by itself."}, nil
}

// The model is the go-between: it hands over without asking where a project is, and puts the
// answer in its place by name.
func TestLiveHandover(t *testing.T) {
	undo := agents.Use(append(agents.All(), agents.Agent{Name: "copilot-wsl", Path: "/usr/bin/copilot", WSL: true})...)
	t.Cleanup(undo)
	give := handover.New().Tools(nil)[0]
	live(t, "start", func(t *testing.T, run func(place, ...string) []string) error {
		o, n := New(), &notebooks{}
		var got []string
		o.tools = append(o.tools, n.offer(t).Tools(nil)[0], noted{give, &got})
		replies := run(o, "handover to copilot to understand how the shop-orders step function works and then draw it in this note")
		t.Logf("%s\n%q", got, replies)
		var in struct {
			Task, Then, Folder string
			Screen             bool
		}
		if len(got) != 1 || json.Unmarshal([]byte(got[0]), &in) != nil {
			return fmt.Errorf("handed over %d times: %q", len(got), replies)
		}
		if in.Screen || in.Folder != "" || in.Then == "" || !strings.Contains(in.Task, "shop-orders") || strings.HasSuffix(replies[0], "?") {
			return fmt.Errorf("%+v %q", in, replies)
		}
		return nil
	})
	live(t, "tell", func(t *testing.T, run func(place, ...string) []string) error {
		o := New()
		var got []string
		o.tools = append(o.tools, noted{give, &got})
		replies := run(o, "have copilot add a login to my shop project", "tell copilot to skip the tests")
		t.Logf("%s\n%q", got, replies)
		if len(got) != 2 || !strings.Contains(got[1], `"op":"tell"`) {
			return fmt.Errorf("it was not told: %q", got)
		}
		return nil
	})
	live(t, "screen", func(t *testing.T, run func(place, ...string) []string) error {
		o := New()
		var got []string
		o.tools = append(o.tools, noted{give, &got})
		run(o, "ask copilot why my shop project shows this error that you see on the screen")
		if len(got) != 1 || !strings.Contains(got[0], `"screen":true`) {
			return fmt.Errorf("it was not shown the screen: %q", got)
		}
		return nil
	})
	diagram := "```mermaid\nflowchart TD\n" + strings.Repeat("  ORDER_IMPORTED -->|hold| WAIT_IN_HOLD\n", 60) + "```"
	job := handover.Job{ID: 1, Agent: "Copilot (wsl)", Task: "Explain the shop-orders workflow", Reply: "It has 22 states, and I read all of them.\n\n" + diagram + "\n\n**How it runs.** " + strings.Repeat("A queue starts it and callbacks go on with it. ", 30)}
	for _, x := range [][3]string{
		{"diagram", "Draw the workflow on the open page of Brain Ink", "{{job 1 part 2}}"},
		{"all", "Write the explanation and the diagram into my note in Brain Ink", "{{job 1"},
		{"report", "Add its whole answer to the report", "{{job 1}}"},
	} {
		live(t, x[0], func(t *testing.T, run func(place, ...string) []string) error {
			o, n := New(), &notebooks{}
			o.tools = append(o.tools, n.offer(t).Tools(nil)...)
			replies := run(o, x[1]+"\n(Copilot (wsl) has finished what you handed over for the user. This is what you were to do with the result then. Do not hand it over again.)\n"+job.Handed())
			all := slices.Concat(n.used, o.Report)
			t.Logf("%q\n%q", all, replies)
			if s := strings.Join(all, "\n"); !strings.Contains(s, x[2]) || strings.Contains(s, "WAIT_IN_HOLD") {
				return fmt.Errorf("it was not put there by name: %.600q", all)
			}
			return nil
		})
	}
}
