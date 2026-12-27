package model

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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
	dir := t.TempDir()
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
					t.Setenv("PATH", t.TempDir())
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
