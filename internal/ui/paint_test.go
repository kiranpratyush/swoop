package ui

import (
	"image"
	"image/color"
	xdraw "image/draw"
	"image/png"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestLooks draws every state. With SWOOP_LOOKS=file.png it keeps the picture.
func TestLooks(t *testing.T) {
	var look Look
	if out, err := exec.Command("fc-match", "-f", "%{file}", "sans").Output(); err == nil {
		look.Font = string(out)
	}
	if out, err := exec.Command("fc-match", "-f", "%{file}", "sans:bold").Output(); err == nil {
		look.Bold = string(out)
	}
	p := newPainter(look)
	const w, h = 1100, 700
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.Draw(img, image.Rect(0, 0, w/2, h), image.NewUniform(color.RGBA{240, 240, 238, 255}), image.Point{}, xdraw.Src)
	xdraw.Draw(img, image.Rect(w/2, 0, w, h), image.NewUniform(color.RGBA{24, 25, 38, 255}), image.Point{}, xdraw.Src)
	put := func(s *image.RGBA, x, y int) {
		xdraw.Draw(img, s.Bounds().Add(image.Pt(x, y)), s, image.Point{}, xdraw.Over)
	}
	put(p.glow(Top, w, h, 1), 0, 0)
	put(p.glow(Bottom, w, h, 1), 0, h-GlowWidth)
	put(p.glow(Left, w, h, 1), 0, GlowWidth)
	put(p.glow(Right, w, h, 1), w-GlowWidth, GlowWidth)
	press := labels{"Ctrl+Alt+Enter", "Ctrl+Alt+M", "Ctrl+Alt+Backspace"}
	for i, s := range []state{
		{mode: Listening}, {mode: Listening, taught: true, trusted: true}, {mode: Hearing, heard: "Move this to my other monitor and make it", taught: true}, {muted: true}, {deaf: true, reply: "The microphone does not answer. You can type instead.", failed: true},
		{mode: Working, trusted: true, heard: "Search for flight tickets from Bangalore to Bhubaneswar on the twenty second of February", doing: "opening google.com/travel/flights"},
		{mode: Listening, heard: "What song is playing?", reply: "\u201cAjib Dastan Hai Yeh\u201d by Lata Mangeshkar, on Spotify. Want it on your main monitor?", taught: true, beside: "Copilot (wsl) \u00b7 40 s \u00b7 Viewing StepFunctionDefinition.json"},
		{typing: true}, {typing: true, field: field{"Look for backend jobs in Bangalore, keep the ones that use Go, and wri", 70}},
	} {
		s.mic, s.keys, s.stops, s.press = !s.deaf, true, true, press
		panel := p.panel(s)
		x, y := 40, 30+[]int{0, 66, 132, 236, 302, 0, 0, 0, 0}[i]
		if i > 4 {
			x, y = 600, 24+[]int{0, 178, 366, 508}[i-5]
		}
		put(panel, x, y)
		for _, b := range p.buttons(s) {
			if b.img != nil {
				put(b.img, x+panel.Bounds().Dx()-b.right-b.img.Bounds().Dx(), y+micInset)
			}
		}
	}
	p.panel(state{reply: "Claude did not answer. Say it again.", failed: true})
	for i, f := range p.pointer {
		put(f, 60+i*90, 520)
		put(f, 640+i*90, 610)
	}
	if f := os.Getenv("SWOOP_LOOKS"); f != "" {
		o, err := os.Create(f)
		if err != nil {
			t.Fatal(err)
		}
		defer o.Close()
		png.Encode(o, img)
	}
}

func TestQuestion(t *testing.T) {
	p := newPainter(Look{})
	text := "echo  a\n\n  " + strings.Repeat("x", 200)
	var back strings.Builder
	for _, l := range exact(p.body, text, 300) {
		back.WriteString(l)
	}
	if back.String() != strings.ReplaceAll(text, "\n", "") {
		t.Errorf("shown as %q", back.String())
	}
	s := state{mic: true, keys: true, stops: true, mode: Working, heard: "x", ask: Question{Title: "Run a command", Text: "make", Place: "in ~"}}
	for b, x := range p.buttons(s) {
		if want := Button(b) == Deny || Button(b) == Allow; (x.img != nil) != want {
			t.Errorf("button %d shown: %v", b, x.img != nil)
		}
	}
	short := p.panel(s).Rect.Dy()
	s.ask.Text = text
	if p.panel(s).Rect.Dy() <= short {
		t.Error("a long command is cut off")
	}
	if f := os.Getenv("SWOOP_ASK"); f != "" {
		var look Look
		out, _ := exec.Command("fc-match", "-f", "%{file}", "sans").Output()
		look.Font = string(out)
		out, _ = exec.Command("fc-match", "-f", "%{file}", "sans:bold").Output()
		look.Bold = string(out)
		p = newPainter(look)
		img := image.NewRGBA(image.Rect(0, 0, 920, 260))
		xdraw.Draw(img, img.Rect, image.NewUniform(color.RGBA{200, 202, 210, 255}), image.Point{}, xdraw.Src)
		for i, q := range []Question{{Title: "Run a command", Text: "git log --oneline -5 && go test ./...", Place: "in ~/Projects/swoop"},
			{Title: "Type into a program with a terminal", Text: "sudo pacman -Syu", Place: "in zsh", note: "A voice is not enough: click Allow, or type yes."}} {
			s.ask = q
			panel := p.panel(s)
			x, y := 24+i*450, 24
			xdraw.Draw(img, panel.Rect.Add(image.Pt(x, y)), panel, image.Point{}, xdraw.Over)
			for _, b := range p.buttons(s) {
				if b.img != nil {
					xdraw.Draw(img, b.img.Rect.Add(image.Pt(x+panel.Rect.Dx()-b.right-b.img.Rect.Dx(), y+micInset)), b.img, image.Point{}, xdraw.Over)
				}
			}
		}
		o, _ := os.Create(f)
		defer o.Close()
		png.Encode(o, img)
	}
}
