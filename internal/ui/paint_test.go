package ui

import (
	"image"
	"image/color"
	xdraw "image/draw"
	"image/png"
	"os"
	"testing"
)

// TestLooks draws every state. With SWOOP_LOOKS=file.png it keeps the picture.
func TestLooks(t *testing.T) {
	p := newPainter()
	const w, h = 1100, 640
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
	for i, s := range []state{
		{mode: Listening}, {mode: Hearing, heard: "Move this to my other monitor and make it"}, {muted: true},
		{mode: Working, heard: "Search for flight tickets from Bangalore to Bhubaneswar on the twenty second of February", doing: "opening google.com/travel/flights"},
		{mode: Listening, heard: "What song is playing?", reply: "\u201cAjib Dastan Hai Yeh\u201d by Lata Mangeshkar, on Spotify. Want it on your main monitor?"},
		{mode: Listening, reply: "Claude did not answer. Say it again.", failed: true},
	} {
		s.mic = i != 0
		panel := p.panel(s)
		x, y := 40+(i/3)*560, 36+(i%3)*[]int{110, 190}[i/3]
		put(panel, x, y)
		if s.mic {
			put(p.mic(s.muted), x+panel.Bounds().Dx()-micInset-micSize, y+micInset)
		}
	}
	for i, f := range p.pointer {
		put(f, 60+i*90, 480)
		put(f, 600+i*90, 540)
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
