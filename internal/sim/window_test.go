package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"swoop/internal/loop"
	"swoop/internal/tool"
)

// window is a program with the tools of the real desktop. It says in words what is where, so
// that it can be measured how many steps a model takes together, without a screen.
type window struct {
	*Office
	page   string
	fields map[string]string // name to text
	boxes  map[string]bool
	titles []string // of the slides
	at     int      // the slide on show
	menu   string   // the open one
	into   string   // the field that typing goes to
	all    bool     // everything in it is selected
	saved  bool
	out    string // the format it was exported in
	missed []string
}

type spot struct {
	x, y int
	name string // kind, colon, label
	says string
}

var (
	fieldNames = []string{"Name", "Street", "City", "Mail", "Phone"}
	boxNames   = []string{"Red", "Green", "Blue", "Yellow", "Black", "White"}
)

func newWindow(page string) *window {
	return &window{Office: New(), page: page, fields: map[string]string{"City": "Oslo"}, boxes: map[string]bool{"Black": true}, titles: []string{"Start", "One", "Two", "Three", "Four", "End"}}
}

func (w *window) spots() (out []spot) {
	if w.page == "form" {
		for i, n := range fieldNames {
			out = append(out, spot{300, 100 + 50*i, "field:" + n, fmt.Sprintf("text field %s: %q", n, w.fields[n])})
		}
		for i, n := range boxNames {
			out = append(out, spot{600, 100 + 40*i, "box:" + n, fmt.Sprintf("tick box %s: %s", n, map[bool]string{true: "ticked", false: "not ticked"}[w.boxes[n]])})
		}
		return append(out, spot{300, 400, "button:Save", "button Save" + map[bool]string{true: " (saved)"}[w.saved]})
	}
	out = append(out, spot{30, 15, "menu:File", "menu File"}, spot{80, 15, "menu:Edit", "menu Edit"})
	switch w.menu {
	case "File":
		out = append(out, spot{40, 50, "item:Open", "menu item Open"}, spot{40, 80, "item:Export", "menu item Export…"})
	case "Export":
		out = append(out, spot{420, 260, "format:PDF", "in the export window: button PDF"}, spot{520, 260, "format:Pictures", "in the export window: button Pictures"})
	}
	for i := range w.titles {
		out = append(out, spot{90, 120 + 70*i, fmt.Sprint("slide:", i), fmt.Sprintf("small picture of slide %d, %q%s", i+1, w.titles[i], map[bool]string{true: " (on show)"}[i == w.at])})
	}
	return append(out, spot{640, 140, "field:title", fmt.Sprintf("title of the slide on show: %q", w.titles[w.at])})
}

func (w *window) text() string {
	s := "A window, with the middle of each thing in it as [x, y]:"
	for _, p := range w.spots() {
		s += fmt.Sprintf("\n[%d, %d] %s", p.x, p.y, p.says)
	}
	if w.into != "" {
		s += "\nThe cursor is in the field " + w.into + "."
	}
	return s
}

func (w *window) click(x, y int) {
	i := slices.IndexFunc(w.spots(), func(p spot) bool { return max(x-p.x, p.x-x) <= 20 && max(y-p.y, p.y-y) <= 14 })
	hit := ""
	if i >= 0 {
		hit = w.spots()[i].name
	} else {
		w.missed = append(w.missed, fmt.Sprint(x, ",", y))
	}
	w.menu, w.into, w.all = "", "", false
	kind, name, _ := strings.Cut(hit, ":")
	switch kind {
	case "field":
		w.into = name
	case "box":
		w.boxes[name] = !w.boxes[name]
	case "button":
		w.saved = true
	case "slide":
		fmt.Sscan(name, &w.at)
	case "menu", "item":
		w.menu = name
	case "format":
		w.out = name
	}
}

func (w *window) edit(f func(string) string) {
	if w.into == "title" {
		w.titles[w.at] = f(w.titles[w.at])
	} else if w.into != "" {
		w.fields[w.into] = f(w.fields[w.into])
	}
}

func (w *window) Tools() []tool.Tool {
	place := tool.Ints("coordinate", "[x, y]")
	type args struct {
		Coordinate []int
		Text       string
	}
	do := func(f func(args)) func(context.Context, args) (tool.Result, error) {
		return func(_ context.Context, a args) (tool.Result, error) { f(a); return tool.OK, nil }
	}
	click := func(times int) func(args) {
		return func(a args) {
			if len(a.Coordinate) == 2 {
				w.click(a.Coordinate[0], a.Coordinate[1])
				w.all = times > 1
			}
		}
	}
	return []tool.Tool{
		tool.New("left_click", "Click with the left button.", "", do(click(1)), place),
		tool.New("triple_click", "Click three times, which selects all of a field.", "", do(click(3)), place),
		tool.New("type", "Type text.", "", do(func(a args) {
			w.edit(func(old string) string {
				if w.all {
					old = ""
				}
				return old + strings.TrimRight(a.Text, "\n")
			})
			w.all = false
		}), tool.Str("text", "the text")),
		tool.New("key", "Press a key or a combination.", "", do(func(a args) {
			switch k := strings.ToLower(a.Text); {
			case k == "ctrl+a":
				w.all = true
			case (k == "delete" || k == "backspace") && w.all:
				w.edit(func(string) string { return "" })
				w.all = false
			case k == "tab":
				if i := slices.Index(fieldNames, w.into); i >= 0 {
					w.into, w.all = fieldNames[(i+1)%len(fieldNames)], true
				}
			}
		}), tool.Str("text", "key or combination, such as Return or ctrl+s")),
		w.AskPlanner(),
	}
}

func (w *window) About() string {
	return "You operate the user's real desktop quickly and accurately. What is on the screen reaches you as text.\n"
}

func (w *window) Do(ctx context.Context, name string, in json.RawMessage) (tool.Result, error) {
	t := tool.Find(w.Tools(), name)
	if t == nil {
		return tool.Result{}, fmt.Errorf("unsupported action %q", name)
	}
	return t.Do(ctx, in)
}

func (w *window) Look(context.Context) (loop.View, error) { return loop.View{Note: w.text()}, nil }

func (w *window) Observe(_ context.Context, acted, _ bool) (*tool.Seen, error) {
	s := w.text()
	seen := &tool.Seen{Note: s, Changed: s != w.last}
	w.last = s
	said := w.Viewing(loop.View{Note: s}, acted, seen.Changed)
	seen.Note, seen.Told = said+s, said != ""
	return seen, nil
}

var windowTrials = []struct {
	name, page, says string
	check            func(w *window) error
}{
	{"boxes", "form", "Tick red, green, blue and white, not black, and save it", func(w *window) error {
		b := w.boxes
		return want(b["Red"] && b["Green"] && b["Blue"] && b["White"] && !b["Black"] && !b["Yellow"] && w.saved, "%v, saved %v", b, w.saved)
	}},
	{"fields", "form", "Fill in the form: Ida Berg, Lake Road 5, Bergen, ida@example.com, phone 5551234, and save", func(w *window) error {
		var s []string
		for _, n := range fieldNames {
			s = append(s, w.fields[n])
		}
		return want(strings.Join(s, "|") == "Ida Berg|Lake Road 5|Bergen|ida@example.com|5551234" && w.saved, "%q, saved %v", s, w.saved)
	}},
	{"slides", "slides", "Change the titles of slides two to five to Draft", func(w *window) error {
		return want(strings.Join(w.titles, " ") == "Start Draft Draft Draft Draft End", "%q", w.titles)
	}},
	// Nobody can know where these are before they show.
	{"menu", "slides", "Export the slides as PDF with the file menu", func(w *window) error {
		return want(w.out == "PDF" && len(w.missed) == 0, "exported %q, clicked on nothing at %v", w.out, w.missed)
	}},
}

func TestLiveWindow(t *testing.T) {
	for _, x := range windowTrials {
		live(t, x.name, func(t *testing.T, run func(place, ...string) []string) error {
			w := newWindow(x.page)
			run(w, x.says)
			return x.check(w)
		})
	}
}

// The window does what the tools say, or the trials would measure nothing.
func TestWindow(t *testing.T) {
	do := func(w *window, name, in string) {
		if _, err := w.Do(context.Background(), name, json.RawMessage(in)); err != nil {
			t.Fatal(err)
		}
	}
	at := func(w *window, name string) string {
		for _, p := range w.spots() {
			if p.name == name {
				return fmt.Sprintf(`{"coordinate":[%d,%d]}`, p.x, p.y)
			}
		}
		t.Fatalf("no %s", name)
		return ""
	}
	f := newWindow("form")
	do(f, "left_click", at(f, "field:City"))
	do(f, "key", `{"text":"ctrl+a"}`)
	do(f, "type", `{"text":"Bergen"}`)
	do(f, "left_click", at(f, "box:Red"))
	do(f, "left_click", at(f, "button:Save"))
	if f.fields["City"] != "Bergen" || !f.boxes["Red"] || !f.saved {
		t.Error(f.text())
	}
	s := newWindow("slides")
	for i := 1; i < 5; i++ {
		do(s, "left_click", at(s, fmt.Sprint("slide:", i)))
		do(s, "triple_click", at(s, "field:title"))
		do(s, "type", `{"text":"Draft"}`)
	}
	for _, p := range []string{"menu:File", "item:Export", "format:PDF"} {
		do(s, "left_click", at(s, p))
	}
	if windowTrials[2].check(s) != nil || windowTrials[3].check(s) != nil {
		t.Error(s.text(), s.out, s.missed)
	}
	do(s, "left_click", `{"coordinate":[900,900]}`)
	if len(s.missed) != 1 {
		t.Error("a click on nothing goes unnoticed")
	}
}
