package handover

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

// fake puts pretend agents in the place of the real ones. What each was given is in the
// folder it worked in.
func fake(t *testing.T, scripts map[string]string) *Plugin {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the pretend agents are shell scripts")
	}
	dir := t.TempDir()
	for name, s := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >args\n"+s), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	was := look
	look = 20 * time.Millisecond
	p := New()
	var with []agent
	for _, a := range p.agents { // not those of whoever runs the test
		if scripts[a.command] != "" {
			with = append(with, a)
		}
	}
	p.agents = with
	t.Cleanup(func() { p.Close(); look = was })
	return p
}

func use(p *Plugin, in input) (string, error) {
	raw, _ := json.Marshal(in)
	r, err := p.Tools(nil)[0].Do(context.Background(), raw)
	return r.Text, err
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func folder(t *testing.T) string {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// The answers are as the real programs gave them on 31 December 2026.
func TestAgents(t *testing.T) {
	p := fake(t, map[string]string{
		"claude": `cat >stdin; echo '{"type":"result","subtype":"success","is_error":false,"result":"Fixed it.\n\nDetails","session_id":"c-1","permission_denials":[{"tool_name":"Bash"}]}'`,
		"agy":    `echo '{"conversation_id":"a-1","status":"SUCCESS","response":"Fixed it.\n","num_turns":1}'`,
		"opencode": `cat >stdin
echo '{"type":"step_start","sessionID":"o-1","part":{"type":"step-start"}}'
echo '{"type":"text","sessionID":"o-1","part":{"type":"text","text":"Let me look."}}'
echo '{"type":"step_start","sessionID":"o-1","part":{"type":"step-start"}}'
echo '{"type":"text","sessionID":"o-1","part":{"type":"text","text":"Fixed it."}}'`,
		"code": `f=$(ls -a | grep swoop-handover); (sleep 0.1; echo "Fixed it." >"$f") >/dev/null 2>&1 &`,
	})
	for name, again := range map[string]string{"claude": "--resume\nc-1\n", "agy": "--conversation\na-1\n", "opencode": "--session\no-1\n", "vscode": ""} {
		dir := folder(t)
		s, err := use(p, input{Agent: name, Task: "--fix the bug", Folder: dir})
		if err != nil || !strings.Contains(s, "<answer>\nFixed it.") || strings.Contains(s, "Let me look") {
			t.Error(name, s, err)
			continue
		}
		if name == "claude" && !strings.Contains(s, "not allowed to use: Bash") {
			t.Error("what it was refused is not told:", s)
		}
		given := read(t, dir, "args")
		if strings.Contains(given, "skip-permissions") || strings.Contains(given, "\n--fix") || strings.HasPrefix(given, "--fix") {
			t.Errorf("%s was started with %q", name, given)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, ".swoop-*")); len(left) > 0 {
			t.Error("left behind:", left)
		}
		last, _ := p.find(0)
		s, err = use(p, input{Task: "and test it", Job: last.ID})
		if again == "" {
			if err == nil {
				t.Error(name, "cannot go on, but did:", s)
			}
		} else if err != nil || !strings.Contains(read(t, dir, "args"), again) {
			t.Errorf("%s did not go on with its session: %q %v", name, read(t, dir, "args"), err)
		}
	}
}

func TestBeside(t *testing.T) {
	p := fake(t, map[string]string{"claude": `[ -e quick ] || { sleep 30 & echo $! >child; wait; }; echo '{"result":"ok","session_id":"1"}'`})
	came := make(chan Job, 4)
	p.Done = func(j Job) { came <- j }
	slow, quick := folder(t), folder(t)
	os.WriteFile(filepath.Join(quick, "quick"), nil, 0o600)
	t0 := time.Now()
	if s, err := use(p, input{Task: "long", Folder: slow}); err != nil || !strings.HasPrefix(s, "Job 1: Claude Code has started") {
		t.Fatal(s, err)
	}
	if _, err := use(p, input{Task: "another", Folder: slow}); err == nil || !strings.Contains(err.Error(), "still at job 1") {
		t.Error("two at once in one folder:", err)
	}
	if _, err := use(p, input{Task: "short", Folder: quick, Then: "draw it"}); err != nil {
		t.Fatal(err)
	}
	if j := <-came; j.ID != 2 || j.Then != "draw it" || j.Summary() != "Claude Code: ok" {
		t.Errorf("%+v", j)
	}
	if s, err := use(p, input{Op: "result", Job: 1}); err != nil || !strings.Contains(s, "has been at it") {
		t.Error(s, err)
	}
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(filepath.Join(slow, "child")); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := use(p, input{Op: "stop", Job: 1}); err != nil {
		t.Error(err)
	}
	if j := <-came; j.ID != 1 || !j.Stopped() {
		t.Errorf("%+v", j)
	}
	if time.Since(t0) > 10*time.Second {
		t.Error("it was waited for")
	}
	if runtime.GOOS == "linux" { // what it had started is gone too, or about to be
		pid := strings.TrimSpace(read(t, slow, "child"))
		for i := 0; ; i++ {
			b, err := os.ReadFile("/proc/" + pid + "/stat")
			if err != nil || strings.Contains(string(b), ") Z ") {
				break
			} else if i > 100 {
				t.Fatal("what the agent had started goes on")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

func TestFailures(t *testing.T) {
	p := fake(t, map[string]string{
		"claude": `echo '{"is_error":true,"result":"You have hit your limit","session_id":"1"}'; exit 1`,
		"agy":    `echo "please sign in" >&2; exit 2`,
	})
	dir := folder(t)
	for name, want := range map[string]string{"claude": "hit your limit", "agy": "please sign in"} {
		if s, err := use(p, input{Agent: name, Task: "x", Folder: dir}); err != nil || !strings.Contains(s, "did not finish") || !strings.Contains(s, want) {
			t.Error(name, s, err)
		}
	}
	for _, bad := range []input{{Folder: dir}, {Task: "x"}, {Task: "x", Folder: "some/where"}, {Task: "x", Folder: dir, Agent: "vscode"}, {Task: "x", Job: 9}, {Op: "dance"}} {
		if s, err := use(p, bad); err == nil {
			t.Errorf("%+v: %s", bad, s)
		}
	}
}

// Nothing starts unless the user has seen who does what and where.
func TestAsks(t *testing.T) {
	p := fake(t, map[string]string{"claude": "exit 1"})
	dir := folder(t)
	is := tool.TraitsOf(p.Tools(nil)[0])
	raw, _ := json.Marshal(input{Task: "fix it", Folder: dir})
	r, err := is.Ask(raw)
	if err != nil || r == nil || r.Text != "fix it" || r.Place != dir || !strings.Contains(r.Title, "Claude Code") {
		t.Error(r, err)
	}
	if r, err := is.Ask(json.RawMessage(`{"op":"result"}`)); r != nil || err != nil {
		t.Error("asked to look:", r, err)
	}
	if is.Harmless || is.Again != nil || !is.Exact {
		t.Error("it would run in a dry run, by itself later, or not as approved")
	}
}
