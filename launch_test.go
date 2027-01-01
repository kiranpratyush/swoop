//go:build linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLauncher starts what the icon starts, with a script in place of swoop.
func TestLauncher(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }
	script, err := os.ReadFile("desktop/swoop-launch")
	if err != nil {
		t.Fatal(err)
	}
	write("app/swoop-launch", string(script))
	write("app/swoop", `#!/bin/bash
echo "${1:-start}" >>"$HOME/did"
[ "$1" = type ] && { [ -e "$HOME/runs" ]; exit; }
[ -e /proc/$$/fd/9 ] && echo "has the lock" >>"$HOME/did"
read -rt 0.5; [ $? -gt 128 ] || echo "its input ended" >>"$HOME/did"
echo "swoop: no screen" >&2
exit 1
`)
	write("bin/notify-send", "#!/bin/bash\necho \"$@\" >>\"$HOME/told\"\n")
	write("bin/xdg-terminal-exec", "#!/bin/bash\necho terminal >>\"$HOME/did\"\n")
	launch := func() *exec.Cmd {
		c := exec.Command(filepath.Join(dir, "app/swoop-launch"))
		c.Env = []string{"HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "PATH=" + dir + "/bin:" + os.Getenv("PATH")}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		return c
	}

	launch().Wait()
	if did := read("did"); did != "terminal\n" {
		t.Errorf("before setup: %q", did)
	}
	write(".config/swoop/config", "")
	os.MkdirAll(filepath.Join(dir, ".local/share/swoop/models"), 0o700)
	write("did", "")
	first := launch()
	time.Sleep(200 * time.Millisecond)
	launch().Wait() // a double click
	first.Wait()
	if did := read("did"); strings.Count(did, "start") != 1 || strings.Contains(did, "has the lock") || strings.Contains(did, "input ended") {
		t.Errorf("two clicks: %q", did)
	}
	if told := read("told"); !strings.Contains(told, "swoop: no screen") {
		t.Errorf("the user was told %q", told)
	}
	write("did", "")
	write("runs", "")
	launch().Wait()
	if did := read("did"); did != "type\n" {
		t.Errorf("while it runs: %q", did)
	}
}
