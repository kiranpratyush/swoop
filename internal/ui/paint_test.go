package ui

import (
	"image"
	"image/color"
	xdraw "image/draw"
	"image/png"
	"os"
	"os/exec"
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
		{mode: Listening}, {mode: Listening, taught: true}, {mode: Hearing, heard: "Move this to my other monitor and make it", taught: true}, {muted: true}, {deaf: true, reply: "The microphone does not answer. You can type instead.", failed: true},
		{mode: Working, heard: "Search for flight tickets from Bangalore to Bhubaneswar on the twenty second of February", doing: "opening google.com/travel/flights"},
		{mode: Listening, heard: "What song is playing?", reply: "\u201cAjib Dastan Hai Yeh\u201d by Lata Mangeshkar, on Spotify. Want it on your main monitor?", taught: true},
		{typing: true}, {typing: true, field: field{"Look for backend jobs in Bangalore, keep the ones that use Go, and wri", 70}},
	} {
		s.mic, s.keys, s.stops, s.press = !s.deaf, true, true, press
		panel := p.panel(s)
		x, y := 40, 30+[]int{0, 66, 132, 236, 302, 0, 0, 0, 0}[i]
		if i > 4 {
			x, y = 600, 24+[]int{0, 178, 340, 482}[i-5]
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
