package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"swoop/internal/agents"
)

func TestChoose(t *testing.T) {
	claude, copilot, agy := models[0], models[1], models[2]
	for _, x := range []struct {
		name, typed string
		all         []found
		want        string // executor, planner
	}{
		{"claude alone", "", []found{{claude, true}}, "claude-haiku-5-5 claude-sonnet-5-6"},
		{"copilot alone", "", []found{{copilot, true}}, "copilot copilot"},
		{"the one that is signed in", "\n", []found{{claude, false}, {copilot, true}}, "copilot copilot"},
		{"the user decides", "2\n", []found{{claude, true}, {copilot, true}}, "copilot copilot"},
		{"nonsense", "9\n", []found{{claude, true}, {copilot, true}}, "claude-haiku-5-5 claude-sonnet-5-6"},
		{"agy plans when asked to", "1\ny\n", []found{{claude, true}, {agy, true}}, "claude-haiku-5-5 gemini-helium-low"},
		{"agy does not by itself", "\n", []found{{claude, true}, {agy, true}}, "claude-haiku-5-5 claude-sonnet-5-6"},
		{"agy alone", "", []found{{agy, true}}, "gemini-4-neon-low gemini-helium-low"},
		{"agy acts when asked to", "2\n", []found{{claude, true}, {agy, true}}, "gemini-4-neon-low gemini-helium-low"},
		{"nobody knows whether agy is signed in", "\n", []found{{claude, false}, {agy, true}}, "claude-haiku-5-5 claude-sonnet-5-6"},
		{"nothing", "", nil, " "},
	} {
		var out strings.Builder
		g := guide{in: bufio.NewReader(strings.NewReader(x.typed)), out: &out}
		if set := g.choose(x.all); set["executor"]+" "+set["planner"] != x.want {
			t.Errorf("%s: %v\n%s", x.name, set, out.String())
		}
	}
}

// Setup offers what it finds, and takes only what is said to be right.
func TestLocate(t *testing.T) {
	defer agents.Use()()
	self, _ := os.Executable()
	t.Setenv("PATH", t.TempDir())
	var out strings.Builder
	g := guide{in: bufio.NewReader(strings.NewReader("\n/no/such/agy\n" + self + "\n\n\n")), out: &out}
	all, set := g.locate() // Claude Code: none; Copilot: a mistake, then this program; agy, OpenCode: none
	if len(all) != 1 || all[0].command != "copilot" || len(set) != 1 || set["agent.copilot"] != `"`+self+`"` {
		t.Errorf("%+v %v\n%s", all, set, out.String())
	}
	path := filepath.Join(t.TempDir(), "swoop", "config")
	configure(path, set)
	configure(path, set)
	if b, _ := os.ReadFile(path); strings.Count(string(b), "\nagent.copilot = ") != 1 {
		t.Errorf("%s", b)
	}
}

func TestConfigure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "swoop", "config")
	if err := configure(path, map[string]string{"executor": "copilot", "planner": "gemini-helium-low"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if s := string(b); !strings.Contains(s, "\nexecutor = copilot\n") || !strings.Contains(s, "\nplanner = gemini-helium-low\n") || !strings.Contains(s, "\ntriage = claude-haiku-5-5\n") {
		t.Errorf("%s", s)
	}
	os.WriteFile(path, []byte("# mine\npatience = 2s\n  executor=x\n"), 0o600)
	configure(path, map[string]string{"executor": "claude-haiku-5-5", "advisor": "off"})
	if b, _ := os.ReadFile(path); string(b) != "# mine\npatience = 2s\nexecutor = claude-haiku-5-5\nadvisor = off\n" {
		t.Errorf("%s", b)
	}
}
