//go:build linux

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"swoop/internal/apps"
	"swoop/internal/apps/code"
)

const javaFile = `package demo;

public class UserService {
    private int maxRetries = 3;

    public String greet(String name) {
        return "hi " + name;
    }
}
`

// editor opens a private VS Code with the extension on a small project.
func editor(t *testing.T, with ...string) (*world, string) { return editorIn(t, true, with...) }

// editorIn does so with or without trust in the project.
func editorIn(t *testing.T, trusted bool, with ...string) (*world, string) {
	const bin = "/usr/share/code/code"
	if _, err := os.Stat(bin); err != nil {
		t.Skip("VS Code is not installed")
	}
	w := setupApp(t, "")
	dir := filepath.Dir(w.log)
	proj := filepath.Join(dir, "proj")
	os.MkdirAll(proj+"/src", 0o700)
	os.WriteFile(proj+"/src/UserService.java", []byte(javaFile), 0o600)
	os.WriteFile(proj+"/.env", []byte("API_KEY=verysecret\n"), 0o600)
	os.WriteFile(proj+"/notes.txt", []byte("one\ntwo\nthree\n"), 0o600)
	os.WriteFile(proj+"/go.mod", []byte("module demo\n\ngo 1.22\n"), 0o600)
	os.WriteFile(proj+"/main.go", []byte("package main\n\nimport (\n\t\"errors\"\n\t\"fmt\"\n)\n\nfunc load() error { return errors.New(\"x\") }\n\nfunc main() {\n\tuserName := \"ada\"\n\terr := load()\n\n}\n\nvar _ = fmt.Sprint\n"), 0o600)
	os.MkdirAll(dir+"/data/User", 0o700)
	os.MkdirAll(dir+"/ext", 0o700)
	for _, e := range with { // the user's own copies, read only in effect: settings live in dir
		os.Symlink(e, filepath.Join(dir, "ext", filepath.Base(e)))
	}
	os.WriteFile(dir+"/data/User/settings.json", []byte(`{"workbench.startupEditor":"none","security.workspace.trust.enabled":`+strconv.FormatBool(!trusted)+`,"security.workspace.trust.startupPrompt":"never","telemetry.telemetryLevel":"off","update.mode":"none","chat.disableAIFeatures":true,"go.toolsManagement.checkForUpdates":"off","go.toolsManagement.autoUpdate":false,"go.survey.prompt":false,"go.showWelcome":false,"extensions.autoUpdate":false,"extensions.autoCheckUpdates":false,"editor.formatOnSave":false,"keyboard.dispatch":"keyCode"}`), 0o600)
	ext, _ := filepath.Abs("../../vscode")
	w.start(bin, "--user-data-dir="+dir+"/data", "--extensions-dir="+dir+"/ext", "--extensionDevelopmentPath="+ext, "--ozone-platform=wayland",
		"--disable-gpu", "--no-sandbox", "--skip-welcome", "--password-store=basic", proj)
	w.until("the bridge", func() bool { m, _ := filepath.Glob(dir + "/swoop-code/*.sock"); return len(m) > 0 })
	return w, proj
}

func TestCodeBridge(t *testing.T) {
	w, proj := editor(t)
	c := code.New()
	c.Dir = filepath.Join(filepath.Dir(w.log), "swoop-code")
	defer c.Close()
	ctx := context.Background()
	do := func(in map[string]any) (string, error) {
		t.Helper()
		b, _ := json.Marshal(in)
		t0 := time.Now()
		s, err := c.Do(ctx, b)
		t.Logf("%5dms %s -> %.200q %v", time.Since(t0).Milliseconds(), b, s, err)
		return s, err
	}
	must := func(in map[string]any) string {
		t.Helper()
		s, err := do(in)
		if err != nil {
			t.Error(err)
		}
		return s
	}
	file := func(p string) string { b, _ := os.ReadFile(filepath.Join(proj, p)); return string(b) }

	must(map[string]any{"op": "open", "path": "user service"})
	var see string
	w.until("the editor to describe itself", func() bool { see = c.Describe(ctx, apps.Window{Class: "code"}); return see != "" })
	t.Log(see)
	must(map[string]any{"op": "edit", "from_line": 5, "text": "\n    public static void main(String[] args) {\n        System.out.println(\"x\");\n    }"})
	must(map[string]any{"op": "edit", "from_line": 4, "to_line": 4, "text": "    private int maxRetries = 5;"})
	must(map[string]any{"op": "goto", "query": "greet"})
	must(map[string]any{"op": "command", "name": "save"})
	got := file("src/UserService.java")
	if !strings.Contains(got, "= 5;\n\n    public static void main(String[] args) {\n        System.out.println(\"x\");\n    }\n\n    public String greet") {
		t.Errorf("file is now:\n%s", got)
	}
	must(map[string]any{"op": "create", "path": "src/model/BinaryTree.java", "text": "class BinaryTree {\n}\n"})
	if file("src/model/BinaryTree.java") == "" {
		t.Error("file not created")
	}
	must(map[string]any{"op": "insert", "text": "// end"})
	must(map[string]any{"op": "command", "name": "undo"})
	for _, bad := range []map[string]any{
		{"op": "create", "path": "../outside.txt", "text": "x"}, {"op": "create", "path": "/tmp/swoop-outside.txt"}, {"op": "create", "path": "notes.txt"},
		{"op": "edit", "from_line": 900, "text": "x"}, {"op": "command", "name": "workbench.action.quit"}, {"op": "constructor"},
	} {
		if _, err := do(bad); err == nil {
			t.Errorf("%v was allowed", bad)
		}
	}
	must(map[string]any{"op": "open", "path": ".env"})
	if s := c.Describe(ctx, apps.Window{Class: "code"}); strings.Contains(s, "verysecret") || !strings.Contains(s, "withheld") {
		t.Errorf("a secrets file was read out: %q", s)
	}
	if s := must(map[string]any{"op": "search", "query": "maxRetries"}); !strings.Contains(s, "UserService.java:4") {
		t.Errorf("search found %q", s)
	}
	if _, err := do(map[string]any{"op": "terminal", "text": "touch ran.txt"}); err == nil || file("ran.txt") != "" {
		t.Error("a model can run a command through the editor")
	}
}

// In a new folder, which nobody has said they trust yet, files can be written and nothing run.
func TestUntrustedFolder(t *testing.T) {
	w, proj := editorIn(t, false)
	c := code.New()
	c.Dir = filepath.Join(filepath.Dir(w.log), "swoop-code")
	defer c.Close()
	do := func(in string) error { _, err := c.Do(context.Background(), json.RawMessage(in)); return err }
	if err := do(`{"op":"create","path":"dance.go","text":"package main\n"}`); err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(proj + "/dance.go"); string(b) != "package main\n" {
		t.Errorf("wrote %q", b)
	}
	for _, name := range []string{"run", "debug", "run_tests"} {
		if err := do(`{"op":"command","name":"` + name + `"}`); err == nil || !strings.Contains(err.Error(), "trust") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Dictated code, misheard the way it really is, has to come out as the code meant.
func TestLiveDictation(t *testing.T) {
	if os.Getenv("SWOOP_LIVE") == "" {
		t.Skip("set SWOOP_LIVE=1 to run against the real Claude CLI")
	}
	w, proj := editor(t)
	w.realHome()
	keep := w.env[:0]
	for _, e := range w.env {
		if !strings.HasPrefix(e, "ANTHROPIC_") {
			keep = append(keep, e)
		}
	}
	w.env = append(keep, "XDG_STATE_HOME="+filepath.Dir(w.log), "SWOOP_FOCUS=code", "SWOOP_DEBUG="+os.Getenv("SWOOP_DEBUG"))
	for _, say := range []string{
		"open user service and go to line five. (The other recogniser heard: \"open use a service and go to line 5\")",
		"public static with mainstream arcs (The other recogniser heard: \"public static void mainstream args\")",
		"rename max retries to retry limit and save the file",
	} {
		w.swoop("-via", "claude", "-planner", "claude-sonnet-5-6", say)
	}
	b, _ := os.ReadFile(proj + "/src/UserService.java")
	got := string(b)
	for _, want := range []string{"public static void main(String[] args)", "retryLimit = 3"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing from:\n%s", want, got)
		}
	}
}
