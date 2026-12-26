//go:build linux

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"swoop/internal/apps"
	"swoop/internal/apps/code"
)

// film records a take of the demo: the real swoop, real models and real websites, in a browser
// and an editor that nobody has used before. SWOOP_FILM names the directory for it, and
// SWOOP_LIVE must be set too. Nothing is sped up or cut.
func film(t *testing.T, w *world, take string, args []string, parts ...any) {
	out := os.Getenv("SWOOP_FILM")
	os.MkdirAll(out, 0o700)
	wav := filepath.Join(out, take+".wav")
	recording(t, wav, parts...)
	camera := filepath.Join(out, "film")
	if b, err := exec.Command("go", "build", "-o", camera, "./film").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	c := exec.Command(camera, filepath.Join(out, take+".mkv"))
	c.Env = w.env
	first, _ := c.StdoutPipe()
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	var b [32]byte
	n, _ := first.Read(b[:])
	start, _ := strconv.ParseInt(strings.TrimSpace(string(b[:n])), 10, 64)
	log, _ := w.session(append([]string{"-mic", wav, "-via", "claude"}, args...)...)
	type line struct {
		At   float64
		Text string
	}
	var lines []line
	want := 0
	for _, p := range parts {
		if _, ok := p.(string); ok {
			want++
		}
	}
	size, quiet := 0, time.Now()
	for end := time.Now().Add(150 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		s := log.String()
		if len(s) > size {
			for _, l := range strings.Split(strings.ReplaceAll(s[size:], "\r\033[K", "\n"), "\n") {
				if strings.TrimSpace(l) != "" {
					lines = append(lines, line{float64(time.Now().UnixMilli()-start) / 1000, l})
				}
			}
			size, quiet = len(s), time.Now()
		}
		if strings.Contains(s, "microphone closed") && time.Since(quiet) > 6*time.Second {
			break
		}
	}
	c.Process.Signal(os.Interrupt)
	c.Wait()
	j, _ := json.MarshalIndent(lines, "", " ")
	os.WriteFile(filepath.Join(out, take+".json"), j, 0o600)
}

func TestFilmWeb(t *testing.T) {
	if os.Getenv("SWOOP_FILM") == "" {
		t.Skip("set SWOOP_FILM to a directory to record the demo")
	}
	for _, x := range []struct {
		take, url string
		parts     []any
	}{
		{"flights", "https://www.google.com/travel/flights?hl=en&curr=EUR", []any{4 * time.Second, "Find me a nonstop flight from Berlin to Lisbon on the twelfth of March, one way. Which one is the cheapest?", 45 * time.Second}},
		{"map", "https://www.openstreetmap.org/#map=13/52.5200/13.4050", []any{4 * time.Second, "Show me the walking route from the Brandenburg Gate to the Berlin TV tower. How long does it take?", 40 * time.Second}},
		{"wiki", "https://en.wikipedia.org/wiki/Main_Page", []any{4 * time.Second, "Look up the Voyager one spacecraft and tell me how far away it is.", 25 * time.Second, "Now show me the picture it took of Earth.", 25 * time.Second}},
	} {
		t.Run(x.take, func(t *testing.T) {
			w := liveApp(t, "")
			dir := filepath.Dir(w.log)
			w.env = append(w.env, "SWOOP_FOCUS=brave-browser")
			w.start("brave", "--user-data-dir="+dir, "--remote-debugging-port=0", "--no-first-run", "--ozone-platform=wayland", "--disable-gpu", "--password-store=basic",
				"--lang=en", "--force-device-scale-factor=1.25", "--app="+x.url)
			w.until("the browser", func() bool { _, err := os.Stat(dir + "/DevToolsActivePort"); return err == nil })
			time.Sleep(6 * time.Second)
			film(t, w, x.take, []string{"-planner", "off"}, x.parts...)
		})
	}
}

func TestFilmCode(t *testing.T) {
	if os.Getenv("SWOOP_FILM") == "" {
		t.Skip("set SWOOP_FILM to a directory to record the demo")
	}
	m, _ := filepath.Glob(os.Getenv("HOME") + "/.vscode/extensions/golang.go-*")
	if len(m) == 0 {
		t.Skip("needs VS Code with the Go extension")
	}
	w, proj := editor(t, m[0])
	w.realHome()
	w.env = append(w.env, "SWOOP_FOCUS=code")
	os.WriteFile(filepath.Join(proj, "main.go"), []byte("package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\tnames := os.Args[1:]\n\n}\n"), 0o600)
	settings := filepath.Join(filepath.Dir(w.log), "data/User/settings.json")
	s, _ := os.ReadFile(settings)
	os.WriteFile(settings, []byte(strings.TrimSuffix(string(s), "}")+`,"window.zoomLevel":1.6,"editor.minimap.enabled":false}`), 0o600)
	c := code.New()
	c.Dir = filepath.Join(filepath.Dir(w.log), "swoop-code")
	w.until("open", func() bool {
		ok, _, err := c.Quick(context.Background(), apps.Window{Class: "code"}, map[string]any{"op": "open", "path": "main.go"})
		return ok && err == nil
	})
	c.Close()
	time.Sleep(4 * time.Second)
	g := 1300 * time.Millisecond
	film(t, w, "code", []string{"-planner", "off"}, 3*time.Second, "go to line ten", g, "for each name in names", g, "fmt dot print line", g, "quote hello", g, "comma name", g, "save the file", 4*time.Second)
}
