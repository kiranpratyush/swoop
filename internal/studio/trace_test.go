package studio

import (
	"image"
	"image/color"
	"testing"
	"time"
)

// Seen close, what is dark between light is filled, such as an eye. The dark behind the
// subject is not, though it is just as dark.
func TestCloser(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 0, 400, 400))
	for y := range 400 {
		for x := range 400 {
			c := color.RGBA{230, 200, 180, 255}
			if x < 150 || dist(Pt{float64(x), float64(y)}, Pt{260, 200}) < 7 {
				c = color.RGBA{20, 20, 20, 255}
			}
			m.SetRGBA(x, y, c)
		}
	}
	p := &Picture{img: m}
	// The area is twice as wide as the picture, which stands in the middle.
	ls, seen := p.Closer(800, 400, Box{300, 120, 240, 160}, 10*time.Second)
	if seen == nil || seen.Bounds().Dx() != 240 || len(ls) == 0 {
		t.Fatalf("%d lines", len(ls))
	}
	long := 0.0
	for _, l := range ls {
		for i, q := range l {
			if dist(q, Pt{460, 200}) > 10 {
				t.Fatalf("%v is not in the eye", q)
			}
			long += dist(l[max(0, i-1)], q)
		}
	}
	if long < 50 {
		t.Errorf("the eye is not filled: %.0f", long)
	}
	if ls, _ := p.Closer(800, 400, Box{0, 0, 90, 90}, time.Second); ls != nil {
		t.Error("something was found beside the picture")
	}
}
