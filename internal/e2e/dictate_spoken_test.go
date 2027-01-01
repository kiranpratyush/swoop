//go:build linux

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"swoop/internal/apps"
	"swoop/internal/apps/code"
	"testing"
	"time"
)

// The whole way: a voice, the recognisers, the editor. No model is reachable.
func TestSpokenDictation(t *testing.T) {
	m, _ := filepath.Glob(os.Getenv("HOME") + "/.vscode/extensions/golang.go-*")
	if len(m) == 0 {
		t.Skip("needs VS Code with the Go extension")
	}
	w, proj := editor(t, m[0])
	w.realHome()
	w.env = append(w.env, "SWOOP_FOCUS=code")
	c := code.New()
	c.Dir = filepath.Join(filepath.Dir(w.log), "swoop-code")
	w.until("open", func() bool {
		ok, _, err := c.Quick(context.Background(), apps.Window{Class: "code"}, map[string]any{"op": "open", "path": "main.go"})
		return ok && err == nil
	})
	c.Close()
	wav := filepath.Join(filepath.Dir(w.log), "say.wav")
	g := 900 * time.Millisecond
	recording(t, wav, 1500*time.Millisecond, "go to line thirteen", g, "if error is not nil", g, "fmt dot print line", g, "quote hello world", g, "undo that", g, "undo that", g,
		"okay, print hello world", g, "okay", g, "save the file", 4*time.Second)
	out, _ := w.session("-mic", wav, "-via", "api", "-planner", "off")
	w.until("the loop", func() bool {
		return strings.Contains(out.String(), "print line") || strings.Contains(out.String(), "println")
	})
	file := func() string { b, _ := os.ReadFile(filepath.Join(proj, "main.go")); return string(b) }
	w.until("the save", func() bool { return strings.Contains(file(), "if err != nil") })
	if got := file(); !strings.Contains(got, "\tif err != nil {\n\t\treturn err\n\t\tfmt.Println(\"hello world\")\n\t}\n") {
		t.Errorf("file is now\n%s", got)
	}
	if strings.Contains(out.String(), "turn 1") {
		t.Error("something needed a model")
	}
}
