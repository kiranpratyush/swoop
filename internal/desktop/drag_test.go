package desktop

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"swoop/internal/keys"
	"swoop/internal/platform"
)

type dragged struct {
	*pair
	did   []string
	moved time.Time
	rest  time.Duration // of the pointer before the grab
}

func (l *dragged) Display(name string) (platform.Display, error) {
	return dragGlass{glass{l.pair, name}, l}, nil
}

type dragGlass struct {
	glass
	l *dragged
}

func (g dragGlass) Move(x, y, w, h int) error {
	g.l.moved = time.Now()
	return g.glass.Move(x, y, w, h)
}

func (g dragGlass) Button(_ uint32, down bool) error {
	if down {
		g.l.rest = time.Since(g.l.moved)
		g.l.did = append(g.l.did, "down")
	} else {
		g.l.did = append(g.l.did, "up")
	}
	return nil
}

func (g dragGlass) Hold(m uint32) error {
	g.l.did = append(g.l.did, map[uint32]string{0: "free", keys.Alt: "alt"}[m])
	return nil
}

// The program must have seen the pointer before the grab, and a key that is to change the
// drag must not change the grab.
func TestDrag(t *testing.T) {
	l := &dragged{pair: newPair()}
	d, err := Open(Config{MaxLong: 640, Quality: 50}, l)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for text, want := range map[string][]string{"": {"down", "up", "free"}, "alt": {"down", "alt", "up", "free"}} {
		l.did = nil
		in, _ := json.Marshal(map[string]any{"start_coordinate": []int{100, 100}, "coordinate": []int{160, 130}, "text": text})
		if _, err := d.Do(context.Background(), "left_click_drag", in); err != nil {
			t.Fatal(err)
		}
		if l.rest < grip {
			t.Errorf("grabbed after %v", l.rest)
		}
		if !slices.Equal(l.did, want) {
			t.Errorf("%q: %v, want %v", text, l.did, want)
		}
	}
}
