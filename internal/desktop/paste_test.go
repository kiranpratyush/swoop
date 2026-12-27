package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"swoop/internal/keys"
	"swoop/internal/platform"
	"swoop/internal/screen"
)

// board is a program that takes ctrl+v, on a system whose clipboard can be lent.
type board struct {
	*pair
	clip    string
	text    string // what arrived
	pastes  int
	refuses bool // the clipboard holds what could not be given back
	deaf    bool // to ctrl+v
	mods    uint32
}

func (b *board) Display(name string) (platform.Display, error) {
	return boardGlass{glass{b.pair, name}, b}, nil
}

type boardGlass struct {
	glass
	b *board
}

func (g boardGlass) Grab(context.Context) (*screen.Frame, error) {
	f := &screen.Frame{Pix: make([]byte, 640*400*4), W: 640, H: 400, Stride: 640 * 4}
	for i := range min(len(g.b.text), 300) {
		f.Pix[200*f.Stride+4*(100+i)] = 1
	}
	return f, nil
}
func (g boardGlass) Hold(m uint32) error { g.b.mods = m; return nil }
func (g boardGlass) Key(code uint32, down bool) error {
	if down && g.b.mods == keys.Ctrl && code == codes("v")[0] {
		g.b.pastes++
		if !g.b.deaf {
			g.b.text += g.b.clip
		}
	}
	return nil
}
func (g boardGlass) Type(_ context.Context, s string) error { g.b.text += s; return nil }
func (g boardGlass) Lend(s string) (func(), bool) {
	if g.b.refuses {
		return nil, false
	}
	old := g.b.clip
	g.b.clip = s
	return func() { g.b.clip = old }, true
}

func TestPastesLongText(t *testing.T) {
	long := strings.Repeat("words that go on ", 10)
	for _, x := range []struct {
		name, text, class string
		refuses           bool
		pastes            int
	}{
		{"long", long, "notes", false, 1},
		{"short", "a label", "notes", false, 0},
		{"lines, with their Returns and Tabs as keys", long + "\n\t" + long + "\nend", "notes", false, 2},
		{"a picture on the clipboard", long, "notes", true, 0},
		{"a terminal", long, "foot", false, 0},
	} {
		b := &board{pair: newPair(), clip: "the user's", refuses: x.refuses}
		b.ws = []platform.Window{{ID: "w", Class: x.class, Monitor: "A", Focused: true}}
		d, err := Open(Config{MaxLong: 640, Quality: 50}, b)
		if err != nil {
			t.Fatal(err)
		}
		if seen, err := d.typeOut(context.Background(), x.text); err != nil || !seen {
			t.Errorf("%s: seen %v, %v", x.name, seen, err)
		}
		if b.text != x.text || b.pastes != x.pastes || b.clip != "the user's" {
			t.Errorf("%s: %d pastes, clipboard %q, text %q", x.name, b.pastes, b.clip, b.text)
		}
	}
}

// Where ctrl+v does nothing, that is said, and the next time it is typed.
func TestTypesWherePastingFails(t *testing.T) {
	b := &board{pair: newPair(), clip: "the user's", deaf: true}
	d, err := Open(Config{MaxLong: 640, Quality: 50}, b)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("words that go on ", 10)
	in, _ := json.Marshal(map[string]string{"text": long})
	r, err := d.Do(context.Background(), "type", in)
	if err != nil || !strings.Contains(r.Text, "may not have arrived") || b.text != "" {
		t.Errorf("%v %q %q", err, r.Text, b.text)
	}
	if _, err := d.Do(context.Background(), "type", in); err != nil || b.text != long || b.pastes != 1 || b.clip != "the user's" {
		t.Errorf("%v, %d pastes, %q, clipboard %q", err, b.pastes, b.text, b.clip)
	}
}
