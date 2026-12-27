//go:build linux

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"swoop/internal/apps"
	"swoop/internal/apps/code"
	"swoop/internal/voice"
)

// film records a take of the demo: the real swoop, real models and real websites, in a browser
// and an editor that nobody has used before. SWOOP_FILM names the directory for it, and
// SWOOP_LIVE must be set too. Nothing is sped up or cut.
func film(t *testing.T, w *world, take string, longest time.Duration, args []string, typed string, parts ...any) {
	out := os.Getenv("SWOOP_FILM")
	os.MkdirAll(out, 0o700)
	wav := filepath.Join(out, take+".wav")
	recordingBy(t, voice.VoiceID, wav, parts...)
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
	if typed != "" {
		go func() {
			for !strings.Contains(log.String(), "Listening.") {
				time.Sleep(50 * time.Millisecond)
			}
			time.Sleep(2 * time.Second)
			for _, a := range [][]string{{bin, "type"}, {"sleep", "1"}, {"wtype", "-d", "45", typed}, {"sleep", "0.6"}, {"wtype", "-k", "Return"}} {
				c := exec.Command(a[0], a[1:]...)
				c.Env = w.env
				if b, err := c.CombinedOutput(); err != nil {
					t.Errorf("%v: %v %s", a, err, b)
				}
			}
		}()
	}
	size, quiet := 0, time.Now()
	for end := time.Now().Add(longest); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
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
		take, url, typed string
		parts            []any
	}{
		{"map", "https://www.openstreetmap.org/#map=13/52.5200/13.4050", "", []any{4 * time.Second, "Show me the walking route from the Brandenburg Gate to the Berlin TV tower. How long does it take?", 40 * time.Second}},
		{"wiki", "https://en.wikipedia.org/wiki/Main_Page", "", []any{4 * time.Second, "Look up the Voyager one spacecraft and tell me how far away it is.", 25 * time.Second, "Now show me the picture it took of Earth.", 25 * time.Second}},
		{"news", "https://news.ycombinator.com/", "", []any{4 * time.Second, "Which three stories on this page have the most comments? Open the discussion of the first one and tell me in one sentence what people say.", 40 * time.Second}},
		{"typed", "https://go.dev/", "Open the release notes of Go 1.26 and tell me what is new in the garbage collector", []any{60 * time.Second, " "}},
	} {
		t.Run(x.take, func(t *testing.T) {
			w := liveApp(t, "")
			w.env = append(w.env, "SWOOP_FOCUS=brave-browser")
			w.browse(x.url, "1.5")
			time.Sleep(6 * time.Second)
			film(t, w, x.take, 150*time.Second, []string{"-planner", "off"}, x.typed, x.parts...)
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
	w.real()
	w.env = append(w.env, "SWOOP_FOCUS=code")
	os.WriteFile(filepath.Join(proj, "main.go"), []byte("package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\tnames := os.Args[1:]\n\n}\n"), 0o600)
	settings := filepath.Join(filepath.Dir(w.log), "data/User/settings.json")
	s, _ := os.ReadFile(settings)
	os.WriteFile(settings, []byte(strings.TrimSuffix(string(s), "}")+`,"window.zoomLevel":1.6,"editor.minimap.enabled":false,"workbench.secondarySideBar.defaultVisibility":"hidden"}`), 0o600)
	c := code.New()
	c.Dir = filepath.Join(filepath.Dir(w.log), "swoop-code")
	w.until("open", func() bool {
		ok, _, err := c.Quick(context.Background(), apps.Window{Class: "code"}, map[string]any{"op": "open", "path": "main.go"})
		return ok && err == nil
	})
	c.Close()
	time.Sleep(4 * time.Second)
	g := 1300 * time.Millisecond
	film(t, w, "code", 150*time.Second, []string{"-planner", "off"}, "", 3*time.Second, "go to line ten", g, "for each name in names", g, "fmt dot print line name", g, "save the file", 4*time.Second)
}

// browse opens a page in a new browser, in which links from elsewhere open too.
func (w *world) browse(url, zoom string) {
	dir := filepath.Dir(w.log)
	os.WriteFile(dir+"/Local State", []byte(`{"brave":{"p3a":{"enabled":false,"notice_acknowledged":true}}}`), 0o600)
	args := []string{"--user-data-dir=" + dir, "--remote-debugging-port=0", "--no-first-run", "--ozone-platform=wayland", "--disable-gpu", "--enable-unsafe-swiftshader", "--password-store=basic",
		"--disable-extensions", "--test-type", "--lang=en", "--force-device-scale-factor=" + zoom,
		"--host-resolver-rules=MAP *.googlesyndication.com 0.0.0.0, MAP *.doubleclick.net 0.0.0.0, MAP *.adtrafficquality.google 0.0.0.0, MAP *.googletagservices.com 0.0.0.0"}
	// Links open in this browser too, as they do on a desktop.
	os.WriteFile(dir+"/bin/xdg-open", []byte("#!/bin/sh\nexec brave '"+strings.Join(args, "' '")+"' \"$1\" >/dev/null 2>&1\n"), 0o700)
	w.start("brave", append(args, url)...)
	w.until("the browser", func() bool { _, err := os.Stat(dir + "/DevToolsActivePort"); return err == nil })
}

// script runs JavaScript in the page of that browser, to set up a scene.
func (w *world) script(js string) string {
	b, _ := os.ReadFile(filepath.Dir(w.log) + "/DevToolsActivePort")
	port, _, _ := strings.Cut(string(b), "\n")
	res, err := http.Get("http://127.0.0.1:" + port + "/json/list")
	if err != nil {
		w.t.Fatal(err)
	}
	defer res.Body.Close()
	var tabs []struct{ Type, WebSocketDebuggerURL string }
	json.NewDecoder(res.Body).Decode(&tabs)
	for _, x := range tabs {
		if x.Type != "page" {
			continue
		}
		c, _, err := websocket.Dial(w.t.Context(), x.WebSocketDebuggerURL, nil)
		if err != nil {
			w.t.Fatal(err)
		}
		defer c.CloseNow()
		q, _ := json.Marshal(map[string]any{"id": 1, "method": "Runtime.evaluate", "params": map[string]any{"expression": js, "returnByValue": true}})
		c.Write(w.t.Context(), websocket.MessageText, q)
		_, m, _ := c.Read(w.t.Context())
		var a struct {
			Result struct{ Result struct{ Value any } }
		}
		json.Unmarshal(m, &a)
		return fmt.Sprint(a.Result.Result.Value)
	}
	w.t.Fatal("no page")
	return ""
}

// TestFilmGame lets two swoops draw and guess against each other in a private room of
// skribbl.io, where no stranger is bothered by it.
func TestFilmGame(t *testing.T) {
	if os.Getenv("SWOOP_FILM") == "" {
		t.Skip("set SWOOP_FILM to a directory to record the demo")
	}
	invite, joined := make(chan string, 1), make(chan bool, 1)
	const tidy = `document.head.insertAdjacentHTML('beforeend','<style>iframe,ins,[id*=ad-],[class*=ad-]{display:none!important}</style>')`
	const words = "house, tree, sun, car, snowman, flower, boat, ladder, cake, fish, umbrella, rainbow, pizza, cactus, glasses"
	const enter = `(()=>{const n=document.querySelector('.input-name');n.value=%q;n.dispatchEvent(new Event('input',{bubbles:true}));document.querySelector(%q).click()})()`
	for _, name := range []string{"Ada", "Bob"} {
		t.Run(name, func(t *testing.T) {
			w := liveApp(t, "")
			w.env = append(w.env, "SWOOP_FOCUS=brave-browser")
			if name == "Ada" {
				w.browse("https://skribbl.io/", "1.25")
				time.Sleep(6 * time.Second)
				w.script(fmt.Sprintf(enter, "swoop Ada", ".button-create"))
				time.Sleep(3 * time.Second)
				w.script(`for(const [k,v] of [['slots','2'],['drawtime','100'],['rounds','2']]){const e=document.querySelector('#item-settings-'+k);e.value=v;e.dispatchEvent(new Event('change',{bubbles:true}))}`)
				w.script(`const c=document.querySelector('#item-settings-customwords');c.value='` + words + `';c.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('#item-settings-customwordsonly').click()`)
				invite <- w.script(`document.querySelector('#input-invite').value`)
				go func() {
					<-joined
					time.Sleep(35 * time.Second) // both know by then what to do
					w.script(`document.querySelector('#button-start-game').click()`)
				}()
			} else {
				w.browse(<-invite, "1.25")
				time.Sleep(6 * time.Second)
				w.script(fmt.Sprintf(enter, "swoop Bob", ".button-play"))
				time.Sleep(2 * time.Second)
				joined <- true
			}
			w.script(tidy)
			film(t, w, "game-"+name, 6*time.Minute, []string{"-planner", "claude-sonnet-5-6"}, "", 3*time.Second,
				"Play this game until it ends. When it is your turn, choose a word and draw it well, in colour. When the other one draws, guess the word in the chat. Do not ask me.", 330*time.Second)
		})
	}
}
