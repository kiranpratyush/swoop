//go:build linux

package e2e

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (w *world) picture(name string) {
	if dir := os.Getenv("SWOOP_LOOK"); dir != "" {
		c := exec.Command("grim", filepath.Join(dir, name+".png"))
		c.Env = w.env
		if b, err := c.CombinedOutput(); err != nil {
			w.t.Log(string(b))
		}
	}
}

func web(t *testing.T, url string, replies ...reply) *world {
	if os.Getenv("SWOOP_WEB") == "" {
		t.Skip("set SWOOP_WEB=1 to try real drawing programs on the web")
	}
	w := setupApp(t, "", replies...)
	w.browse(url, "1.5")
	return w
}

// Labels typed right after the click that opens their field arrive whole, and no letter is
// taken for a shortcut.
func TestWebLabels(t *testing.T) {
	var calls []call
	var want []string
	for i, s := range []string{"Client", "Backend server", "S3 bucket", "9 Presigned URL", "2 upload", "Database"} {
		x, y := 340+i%3*230, 230+i/3*200
		calls = append(calls, call{name: "key", input: `{"text":"r"}`},
			call{name: "left_click_drag", input: fmt.Sprintf(`{"start_coordinate":[%d,%d],"coordinate":[%d,%d]}`, x, y, x+180, y+100)},
			call{name: "double_click", input: fmt.Sprintf(`{"coordinate":[%d,%d]}`, x+90, y+50)},
			call{name: "type", input: fmt.Sprintf(`{"text":%q}`, s)},
			call{name: "key", input: `{"text":"Escape"}`})
		want = append(want, s)
	}
	for site, x := range map[string]struct{ url, texts string }{
		"excalidraw": {"https://excalidraw.com", `JSON.stringify(JSON.parse(localStorage.getItem("excalidraw")||"[]").filter(e=>e.type=="text"&&!e.isDeleted).map(e=>e.originalText))`},
		"tldraw":     {"https://www.tldraw.com", `JSON.stringify([...document.querySelectorAll(".tl-rich-text,.tl-text-content")].map(e=>e.innerText.trim()).filter(Boolean))`},
	} {
		t.Run(site, func(t *testing.T) {
			w := web(t, x.url, reply{calls: calls}, reply{text: "Done."})
			time.Sleep(9 * time.Second) // it loads
			w.picture(site + "-before")
			w.swoop("draw boxes")
			time.Sleep(2 * time.Second)
			w.picture(site + "-labels")
			got := w.script(x.texts)
			for _, s := range want {
				if !strings.Contains(got, `"`+s+`"`) {
					t.Errorf("%q did not arrive: %s", s, got)
				}
			}
		})
	}
}

// Typing over what stands in small fields, as in a dialog for colours: each field gets its own
// number, and the pace leaves none of them behind.
func TestWebFields(t *testing.T) {
	page := `<body style="margin:0;font:14px sans-serif"><script>
	const page = (n) => { document.body.innerHTML = ""; for (let i = 0; i < 9; i++) { const e = document.createElement("input"); e.value = 128;
	 e.style = "position:absolute;width:44px;left:"+(300+i%3*90)+"px;top:"+(120+Math.floor(i/3)*60)+"px"; document.body.append(e); } };
	page(); setInterval(() => { const t = performance.now(); while (performance.now() - t < 60); }, 100); // it is busy
	</script>`
	var calls []call
	var want []string
	for i := range 9 {
		n := fmt.Sprint(11 + i*23)
		want = append(want, n)
		calls = append(calls, call{name: "triple_click", input: fmt.Sprintf(`{"coordinate":[%d,%d]}`, 318+i%3*90, 212+i/3*60)}, call{name: "type", input: fmt.Sprintf(`{"text":%q}`, n)})
	}
	if _, err := exec.LookPath("brave"); err != nil {
		t.Skip("needs brave")
	}
	w := setupApp(t, "", reply{calls: calls}, reply{text: "Done."})
	file := filepath.Join(filepath.Dir(w.log), "fields.html")
	os.WriteFile(file, []byte(page), 0o600)
	w.browse("file://"+file, "1.5")
	time.Sleep(2 * time.Second)
	w.picture("fields-before")
	w.swoop("fill in the fields")
	w.picture("fields")
	if got := w.script(`[...document.querySelectorAll("input")].map(e=>e.value).join(" ")`); got != strings.Join(want, " ") {
		t.Errorf("the fields hold %s\n         want %s", got, strings.Join(want, " "))
	}
}

// A picture traced in a whiteboard, for looking at. SWOOP_PICTURE is the file.
func TestWebPicture(t *testing.T) {
	pic := os.Getenv("SWOOP_PICTURE")
	if pic == "" {
		t.Skip("SWOOP_PICTURE not set")
	}
	for site, x := range map[string]struct{ url, before string }{
		"excalidraw": {"https://excalidraw.com", `{"coordinate":[37,333]}`}, "tldraw": {"https://www.tldraw.com", `{"coordinate":[1141,195]}`},
	} {
		t.Run(site, func(t *testing.T) {
			key := map[string]string{"excalidraw": "p", "tldraw": "d"}[site]
			draw := func(rest string) call {
				return call{name: "draw", input: fmt.Sprintf(`{"region":[260,170,1040,640],"picture":%q%s}`, pic, rest)}
			}
			w := web(t, x.url, reply{calls: []call{{name: "key", input: fmt.Sprintf(`{"text":%q}`, key)}, draw("")}}, reply{calls: []call{draw("")}}, reply{text: "Done."})
			time.Sleep(8 * time.Second)
			w.swoop("draw it")
			w.picture(site + "-picture")
		})
	}
}

// Colours of a palette that swoop's own panel covers.
func TestWebPalette(t *testing.T) {
	pic := os.Getenv("SWOOP_PICTURE")
	if pic == "" {
		t.Skip("SWOOP_PICTURE not set")
	}
	paint := func(rest string) reply {
		return reply{calls: []call{{name: "draw", input: fmt.Sprintf(`{"region":[260,170,1040,640],"picture":%q,"paint":true,"swatches":[1144,149,1180,149,1216,149,1252,149,1144,185,1180,185,1216,185,1252,185,1144,221,1180,221,1216,221,1252,221]%s}`, pic, rest)}}}
	}
	w := web(t, "https://www.tldraw.com", reply{calls: []call{{name: "key", input: `{"text":"d"}`}, {name: "mouse_move", input: `{"coordinate":[1160,120]}`}}}, reply{calls: []call{{name: "left_click", input: `{"coordinate":[1252,393]}`}}}, paint(""), paint(`,"from":3`), reply{text: "Done."})
	time.Sleep(8 * time.Second)
	go func() { time.Sleep(3 * time.Second); w.picture("tldraw-aside") }()
	w.swoop("paint it")
	for _, r := range w.requests() {
		m := r.Messages[len(r.Messages)-1].Content
		t.Log(fmt.Sprint(m)[:min(700, len(fmt.Sprint(m)))])
	}
	w.picture("tldraw-paint")
}

// Without a tool to look for pictures, a model finds one as people do, and draws from it.
func TestLiveDrawFromSearch(t *testing.T) {
	w := liveApp(t, "")
	w.env = append(w.env, "XDG_DOWNLOAD_DIR="+filepath.Dir(w.log)) // nothing is to stay in the user's
	w.browse("https://www.tldraw.com", "1.25")
	time.Sleep(6 * time.Second)
	out, _ := w.swoop("-via", "claude", "-advisor", "off", "draw a realistic horse here, from a photo")
	w.picture("live-horse")
	if !strings.Contains(out, "Took the picture") && !strings.Contains(out, `"picture"`) {
		t.Error("it drew from memory")
	}
}

// The largest picture of the page in front is taken, and can be drawn once another is.
func TestTakeFromPage(t *testing.T) {
	if _, err := exec.LookPath("brave"); err != nil {
		t.Skip("needs brave")
	}
	w := setupApp(t, "", reply{calls: []call{{name: "draw", input: `{"picture":"page"}`}}}, reply{text: "Done."})
	dir := filepath.Dir(w.log)
	img := image.NewRGBA(image.Rect(0, 0, 900, 700))
	for i := range img.Pix {
		img.Pix[i] = uint8(i / 900)
	}
	f, _ := os.Create(filepath.Join(dir, "big.png"))
	png.Encode(f, img)
	f.Close()
	file := filepath.Join(dir, "page.html")
	os.WriteFile(file, []byte(`<img alt="a wide field" src="big.png" width="600">`), 0o600)
	w.browse("file://"+file, "1")
	time.Sleep(2 * time.Second)
	w.swoop("take it")
	r := w.requests()
	m := r[len(r)-1].Messages
	if s := fmt.Sprint(m[len(m)-1].Content); !strings.Contains(s, "Took the picture") || !strings.Contains(s, "900x700") {
		t.Errorf("the model was told %s", s)
	}
}
