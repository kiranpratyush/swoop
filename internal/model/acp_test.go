package model

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"swoop/internal/acp"
	"swoop/internal/agents"
	"swoop/internal/sim"
)

// The test program stands in for a CLI when it is started under that name.
func TestMain(m *testing.M) {
	if os.Getenv("SWOOP_FAKE_CLI") != "" {
		switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
		case "copilot":
			fakeCopilot()
		case "agy":
			fakeAgy()
		}
		return
	}
	os.Exit(m.Run())
}

// fake makes the test program the only CLI there is, called name.
func fake(t *testing.T, name string) {
	t.Helper()
	dir, called := t.TempDir(), name
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), self, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(agents.Use(agents.Agent{Name: called, Path: filepath.Join(dir, name)}))
	t.Setenv("PATH", dir)
	t.Setenv("SWOOP_FAKE_CLI", "1")
}

func TestProgram(t *testing.T) {
	for model, want := range map[string]string{
		"copilot": "copilot", "copilot/gpt-6.1": "copilot", "gemini-4-neon-low": "agy",
		"claude-haiku-5-5": "claude", "copilots": "claude", "deepseek/deepseek-flash": "claude",
	} {
		if command, only := Program(model); command != want || only != (want != "claude") {
			t.Errorf("%s: %s, only %t", model, command, only)
		}
	}
}

// A CLI that is missing, or ends before there is a session, is an error and not a wait.
func TestNoSession(t *testing.T) {
	for _, model := range []string{"copilot", "gemini-4-neon-low"} {
		for _, there := range []bool{false, true} {
			t.Run(model, func(t *testing.T) {
				command, _ := Program(model)
				if fake(t, command); there {
					t.Setenv("SWOOP_FAKE_DIES", "1")
				} else {
					t.Cleanup(agents.Use())
				}
				c, err := NewCLI(Config{Model: model, MaxTurns: 5, Log: io.Discard}, sim.New())
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				failed := make(chan error, 1)
				go func() { _, err := c.Run(context.Background(), "set the alarm", nil); failed <- err }()
				select {
				case err := <-failed:
					if err == nil || !strings.Contains(err.Error(), command) {
						t.Error(err)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("still waiting for it")
				}
			})
		}
	}
}

// A picture that a tool's result cannot carry goes in a message of its own. The one it
// takes the place of ends without a result, and until then the tool must not return.
func TestShow(t *testing.T) {
	said, stdin := io.Pipe()
	stdout, answers := io.Pipe()
	c := child{stdin: stdin, errs: &tail{}, events: make(chan cliEvent, 8)}
	p := newACP(c, acp.NewLines(stdin, stdout), "", dialect{name: "agy", unseen: true})
	p.opened(acp.Session{ID: "s"}, nil)
	go p.follow()
	defer answers.Close()
	lines := make(chan string, 8)
	go func() {
		for in := bufio.NewScanner(said); in.Scan(); {
			lines <- in.Text()
		}
	}()
	if err := p.say(nil, nil, "go"); err != nil {
		t.Fatal(err)
	}
	<-lines
	shown := make(chan bool, 1)
	go func() { shown <- p.show([]picture{{"Current screen:", []byte("jpeg")}}) }()
	if l := <-lines; !strings.Contains(l, `"session/prompt"`) || !strings.Contains(l, "anBlZw==") {
		t.Errorf("sent %s", l)
	}
	select {
	case <-shown:
		t.Error("did not wait until it was taken in")
	case <-time.After(50 * time.Millisecond):
	}
	fmt.Fprintln(answers, `{"id":1,"result":{"stopReason":"end_turn"}}`)
	if !<-shown {
		t.Error("not shown")
	}
	fmt.Fprintln(answers, `{"id":2,"result":{"stopReason":"end_turn"}}`)
	if e := <-p.events; e.Type != "result" || e.IsError || len(p.events) != 0 {
		t.Errorf("%+v, and %d more", e, len(p.events))
	}
	// After an interruption it would start the work again.
	p.interrupt()
	<-lines
	if !p.show([]picture{{"", nil}}) || len(lines) != 0 {
		t.Error("spoke after it was interrupted")
	}
}
