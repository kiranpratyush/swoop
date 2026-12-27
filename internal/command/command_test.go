package command

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"swoop/internal/tool"
)

func TestRun(t *testing.T) {
	t.Setenv("SOME_API_KEY", "verysecret")
	it := New().Tools(nil)[0]
	do := func(in input) (string, error) {
		b, _ := json.Marshal(in)
		r, err := it.Do(context.Background(), b)
		return r.Text, err
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(dir, "here.txt"), nil, 0o600)
	env := map[string]string{"linux": "env", "windows": "Get-ChildItem env:"}[runtime.GOOS]
	if s, err := do(input{Command: "ls; " + env, Folder: dir}); err != nil || !strings.Contains(s, "exit code 0") || !strings.Contains(s, "here.txt") || strings.Contains(s, "verysecret") {
		t.Error(s, err)
	}
	if s, err := do(input{Command: "exit 3"}); err != nil || !strings.Contains(s, "exit code 3") {
		t.Error("a command that fails is an answer, not a fault:", s, err)
	}
	t0 := time.Now()
	if s, err := do(input{Command: "echo started; sleep 30", Seconds: 2}); err == nil || !strings.Contains(err.Error(), "started") || time.Since(t0) > 10*time.Second {
		t.Error("not ended in time:", s, err)
	}
	for _, bad := range []string{"relative", filepath.Join(dir, "none"), filepath.Join(dir, "here.txt")} {
		if _, err := do(input{Command: "ls", Folder: bad}); err == nil {
			t.Error("ran in", bad)
		}
	}
	is := tool.TraitsOf(it)
	raw, _ := json.Marshal(input{Command: "ls", Folder: dir})
	if r, err := is.Ask(raw); err != nil || r.Text != "ls" || r.Place != dir {
		t.Error("the user is asked", r, err)
	}
	if is.Again != nil || is.Harmless || !is.Exact {
		t.Error("a command would run by itself later, or in a dry run, or not as it was approved")
	}
}

func TestOutput(t *testing.T) {
	var o output
	for range 5000 {
		o.Write([]byte("0123456789"))
	}
	o.Write([]byte("\x1b[31mthe end\x1b[0m"))
	if s := o.String(); len(s) > headSize+tailSize+100 || !strings.HasPrefix(s, "0123") || !strings.HasSuffix(s, "the end") || !strings.Contains(s, "left out") {
		t.Errorf("%d bytes, ending in %q", len(s), s[len(s)-20:])
	}
}
