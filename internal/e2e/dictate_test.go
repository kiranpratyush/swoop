//go:build linux

package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swoop/internal/apps"
	"swoop/internal/apps/code"
)

// Spoken code goes through the real editor, the real Go language server and, as many
// people have it, Vim emulation in normal mode.
func TestDictateGo(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls is not installed")
	}
	mine, _ := filepath.Glob(os.Getenv("HOME") + "/.vscode/extensions/golang.go-*")
	vim, _ := filepath.Glob(os.Getenv("HOME") + "/.vscode/extensions/vscodevim.vim-*")
	if len(mine) == 0 {
		t.Skip("the Go extension is not installed")
	}
	for _, mode := range []string{"plain", "vim"} {
		t.Run(mode, func(t *testing.T) {
			exts := mine[:1]
			if mode == "vim" {
				if len(vim) == 0 {
					t.Skip("the Vim extension is not installed")
				}
				exts = append(exts[:1:1], vim[0])
			}
			w, proj := editor(t, exts...)
			c := code.New()
			c.Dir = filepath.Join(filepath.Dir(w.log), "swoop-code")
			defer c.Close()
			ctx := context.Background()
			win := apps.Window{Class: "code"}
			do := func(req map[string]any) error {
				t0 := time.Now()
				_, s, err := c.Quick(ctx, win, req)
				t.Logf("%5dms %v -> %q %v", time.Since(t0).Milliseconds(), req, s, err)
				return err
			}
			say := func(said string) error { return do(map[string]any{"op": "dictate", "said": []string{said, ""}}) }
			cmd := func(name string) { do(map[string]any{"op": "command", "name": name}) }
			text := func() string {
				cmd("save")
				b, _ := os.ReadFile(filepath.Join(proj, "main.go"))
				return string(b)
			}
			start := "package main\n\nimport (\n\t\"errors\"\n\t\"fmt\"\n)\n\nfunc load() error { return errors.New(\"x\") }\n\nfunc main() {\n\tuserName := \"ada\"\n\terr := load()\n\n}\n\nvar _ = fmt.Sprint\n"
			do(map[string]any{"op": "open", "path": "main.go", "line": 13})
			w.until("gopls", func() bool {
				return strings.Contains(c.Describe(ctx, win), "declared and not used")
			})
			if err := say("open the readme and explain fmt dot println"); err == nil {
				t.Error("a request was taken for code")
			}
			if err := say("fmt dot zebra"); err != nil { // offers the list instead
				t.Error(err)
			}
			cmd("dismiss")
			if err := say("print line"); err != nil {
				t.Error("did not go on after the dot:", err)
			}
			if err := say("quote hello world"); err != nil {
				t.Error(err)
			}
			cmd("undo")
			cmd("undo")
			cmd("undo")
			if got := text(); got != start {
				t.Fatalf("three undos should restore the file, but it is\n%s", got)
			}
			do(map[string]any{"op": "goto", "line": 13})
			for _, s := range []string{"if error is not nil", "fmt dot print line user name", "for i from zero to three", "fmt dot print f quote done", "count colon equals five", "plus one"} {
				if err := say(s); err != nil {
					t.Error(s, err)
				}
				if s == "fmt dot print line user name" {
					do(map[string]any{"op": "goto", "line": 16})
				}
			}
			got := text()
			// What follows "return err" gets its own line; a loop puts the cursor in its body.
			want := "\terr := load()\n\tif err != nil {\n\t\treturn err\n\t\tfmt.Println(userName)\n\t}\n\tfor i := 0; i < 3; i++ {\n\t\tfmt.Printf(\"done\")\n\t\tcount := 5 + 1\n\t}\n}"
			if !strings.Contains(got, want) {
				t.Errorf("file is now\n%s\nwant\n%s", got, want)
			}
			do(map[string]any{"op": "preview", "said": "fmt dot print line"})
			if text() != got {
				t.Error("a preview changed the file")
			}
		})
	}
}
