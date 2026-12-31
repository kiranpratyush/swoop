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

var everyone = []string{"claude", "agy", "opencode", "copilot"}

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

func TestAgents(t *testing.T) {
	p := fake(t, everyone...)
	for _, name := range everyone {
		dir := folder(t)
		s, err := use(p, input{Agent: name, Task: "--fix the bug", Folder: dir})
		if err != nil || !strings.Contains(s, "<answer>\nFixed it.\n\nDetails\n</answer>") {
			t.Error(name, s, err)
			continue
		}
		j, _ := p.find(0)
		session := map[string]string{"claude": "c-1"}[name]
		if session == "" {
			session = name + "-1"
		}
		if !strings.HasPrefix(j.Open(), "cd "+dir+" && "+j.agent.open) || !strings.HasSuffix(j.Open(), session) || !strings.Contains(s, j.Open()) {
			t.Errorf("the user cannot open it: %q", j.Open())
		}
		given := read(t, dir, "args")
		if strings.Contains(given, "skip-permissions") || strings.Contains(given, "fix the bug") {
			t.Errorf("%s was started with %q", name, given)
		}
		// Going on, with every step to be allowed
		s, err = use(p, input{Task: "and test it", Job: j.ID, Ask_All: true})
		if err != nil || strings.Contains(s, "the last time") {
			t.Error(name, s, err)
		}
		want := map[string]string{"claude": "", "agy": "session/set_config_option agy-1 default", "opencode": "session/load opencode-1", "copilot": "session/set_config_option copilot-1 off"}[name]
		if name == "claude" {
			if g := read(t, dir, "args"); !strings.Contains(g, "--resume\nc-1\n") || !strings.Contains(g, "--permission-mode\nmanual\n") {
				t.Errorf("claude went on with %q", g)
			}
		} else if l := read(t, dir, "log"); !strings.Contains(l, want) || !strings.Contains(l, "session/load "+session) {
			t.Errorf("%s went on with %q", name, l)
		}
	}
}

func TestPermission(t *testing.T) {
	p := fake(t, everyone...)
	for _, name := range everyone {
		var asked tool.Request
		var answer error
		p.Permit = func(_ context.Context, r tool.Request) error { asked = r; return answer }
		dir := folder(t)
		s, err := use(p, input{Agent: name, Task: "permit", Folder: dir})
		if err != nil || !strings.Contains(s, "chose yes") && !strings.Contains(s, "allow: <nil>make install") {
			t.Error(name, s, err)
		}
		if asked.Text != "make install" || asked.Place != dir || !strings.HasSuffix(asked.Title, "wants to run a command") {
			t.Errorf("%s: the user was asked %+v", name, asked)
		}
		answer = Refusal{Said: "no, make test"}
		if s, err = use(p, input{Agent: name, Task: "permit", Folder: dir}); err != nil || !strings.Contains(s, "no, make test") {
			t.Error(name, "was not told what the user said:", s, err)
		}
		p.Permit = nil
		if s, err = use(p, input{Agent: name, Task: "permit", Folder: dir}); err != nil || !strings.Contains(s, "chose no") && !strings.Contains(s, "deny") {
			t.Error(name, "did it although nobody could be asked:", s, err)
		}
	}
}

func TestQuestion(t *testing.T) {
	p := fake(t, everyone...)
	for _, name := range everyone { // while nobody can answer
		if s, err := use(p, input{Agent: name, Task: "question", Folder: folder(t)}); err != nil || !strings.Contains(s, "decide it yourself") {
			t.Error(name, s, err)
		}
	}
	came, asked := make(chan Job, 4), make(chan Job, 4)
	p.Done, p.Asked = func(j Job) { came <- j }, func(j Job) { asked <- j }
	for _, name := range everyone {
		if p.Open() != "" {
			t.Error("still open:", p.Open())
		}
		if _, err := use(p, input{Agent: name, Task: "question", Folder: folder(t)}); err != nil {
			t.Fatal(err)
		}
		q := <-asked
		if !strings.HasPrefix(q.Question, "Which colour?") || strings.Contains(q.Question, "*") || !strings.Contains(p.Open(), "Which colour?") {
			t.Errorf("%s asked %q", name, q.Question)
		}
		if s, err := use(p, input{Op: "result", Job: q.ID}); err != nil || !strings.Contains(s, "waits for the user's answer to: Which colour?") {
			t.Error(s, err)
		}
		if s, err := use(p, input{Op: "answer", Answer: "blue"}); err != nil {
			t.Error(s, err)
		}
		if _, err := use(p, input{Op: "answer", Answer: "red", Job: q.ID}); err == nil {
			t.Error("answered twice")
		}
		if j := <-came; j.Err != nil || !strings.Contains(j.Reply, "blue") {
			t.Errorf("%s: %q %v", name, j.Reply, j.Err)
		}
	}
}

func TestBeside(t *testing.T) {
	p := fake(t, "claude")
	came := make(chan Job, 4)
	p.Done = func(j Job) { came <- j }
	slow := folder(t)
	t0 := time.Now()
	if s, err := use(p, input{Task: "slow", Folder: slow}); err != nil || !strings.HasPrefix(s, "Job 1: Claude Code has started") {
		t.Fatal(s, err)
	}
	if _, err := use(p, input{Task: "another", Folder: slow}); err == nil || !strings.Contains(err.Error(), "still at job 1") {
		t.Error("two at once in one folder:", err)
	}
	if _, err := use(p, input{Task: "short", Folder: folder(t), Then: "draw it"}); err != nil {
		t.Fatal(err)
	}
	if j := <-came; j.ID != 2 || j.Then != "draw it" || j.Summary() != "Claude Code: Fixed it." {
		t.Errorf("%+v", j)
	}
	if s, err := use(p, input{Op: "result", Job: 1}); err != nil || !strings.Contains(s, "has been at it") {
		t.Error(s, err)
	}
	child := filepath.Join(slow, "child")
	for i := 0; i < 100; i++ {
		if b, _ := os.ReadFile(child); len(b) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := use(p, input{Op: "stop", Job: 1}); err != nil {
		t.Error(err)
	}
	if j := <-came; j.ID != 1 || !j.Stopped() || j.Session != "c-1" {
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
	p := fake(t, "claude", "agy")
	dir := folder(t)
	for _, x := range [][3]string{{"claude", "limit", "hit your limit"}, {"claude", "crash", "please sign in"}, {"agy", "crash", "please sign in"}} {
		if s, err := use(p, input{Agent: x[0], Task: x[1], Folder: dir}); err != nil || !strings.Contains(s, "did not finish") || !strings.Contains(s, x[2]) {
			t.Error(x, s, err)
		}
	}
	for _, bad := range []input{{Folder: dir}, {Task: "x"}, {Task: "x", Folder: "some/where"}, {Task: "x", Folder: dir, Agent: "copilot"}, {Task: "x", Job: 9}, {Op: "dance"}, {Op: "answer", Answer: "x"}} {
		if s, err := use(p, bad); err == nil {
			t.Errorf("%+v: %s", bad, s)
		}
	}
}

// Nothing starts unless the user has seen who does what and where.
func TestAsks(t *testing.T) {
	p := fake(t, "claude")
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

func TestAbout(t *testing.T) {
	for _, x := range [][4]string{
		{"execute", "t", `{"command":"ls","cwd":"/p"}`, "ls"},
		{"execute", "t", `{"command":"ls","cwd":"/q"}`, "in /q:\nls"},
		{"edit", "Write", `{"file_path":"/p/a.go","content":"a\nb\n"}`, "a.go (2 lines)"},
		{"edit", "Edit", `{"path":"/etc/passwd"}`, "/etc/passwd"},
		{"fetch", "Fetch it", `{"url":"https://example.com"}`, "Fetch it\n{\"url\":\"https://example.com\"}"},
	} {
		if _, got := about(x[0], x[1], "/p", json.RawMessage(x[2])); got != x[3] {
			t.Errorf("%s: %q", x[2], got)
		}
	}
}
