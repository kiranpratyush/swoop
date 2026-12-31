//go:build windows

package windows

import (
	"os"
	"os/exec"
	"testing"

	"swoop/internal/platform"
)

// A shell below a program counts, as in VS Code, but not one that Explorer or a browser started.
func TestShell(t *testing.T) {
	c := exec.Command("cmd.exe", "/d", "/k")
	in, err := c.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); c.Process.Kill(); c.Wait() }()
	for class, want := range map[string]bool{"code": true, "someprogram": true, "windowsterminal": true, "cmd": true, "explorer": false, "chrome": false, "msedge": false} {
		if got := (*Windows)(nil).Shell(platform.Window{Class: class, PID: os.Getpid()}); got != want {
			t.Errorf("%s: %v", class, got)
		}
	}
}
