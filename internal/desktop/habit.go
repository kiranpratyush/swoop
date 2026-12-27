package desktop

import (
	"encoding/json"

	"swoop/internal/tool"
)

// Script returns the steps of the current request if repeating them would do the same
// thing again: only those that go by name rather than by place on screen, that are cheap
// to take back, and that all succeeded. Everything else returns nothing.
func (d *Desktop) Script() []tool.Step {
	var out []tool.Step
	for _, s := range d.Diary.Script() {
		t := tool.Find(d.tools, s.Name)
		if t == nil {
			return nil
		}
		again := tool.TraitsOf(t).Again
		if again == nil {
			return nil
		}
		in, how := again(s.Input)
		switch how {
		case tool.Needless:
			continue
		case tool.Never:
			return nil
		}
		s.Input = in
		if out = append(out, s); len(out) > 4 {
			return nil
		}
	}
	return out
}

// sameWindow is for what was done to whichever window had the focus.
func sameWindow(in json.RawMessage) (json.RawMessage, tool.Repeat) {
	var a struct{ Op, ID string }
	if json.Unmarshal(in, &a) != nil || a.Op == "close" || a.ID != "" {
		return nil, tool.Never
	}
	return in, tool.Always
}

// byClass notes the class of a window, because ids do not last.
func (d *Desktop) byClass(in json.RawMessage) (json.RawMessage, tool.Repeat) {
	var a struct{ ID string }
	json.Unmarshal(in, &a)
	class := d.classOf(a.ID)
	if class == "" {
		return nil, tool.Never
	}
	b, _ := json.Marshal(map[string]string{"action": "focus_window", "class": class})
	return b, tool.Always
}

func (d *Desktop) classOf(id string) string {
	ws, _ := d.sys.Windows()
	for _, w := range ws {
		if w.ID == id {
			return w.Class
		}
	}
	return ""
}

// Resolve turns a stored step into one that can be done now.
func (d *Desktop) Resolve(s tool.Step) (tool.Step, bool) {
	var a struct{ Class string }
	if json.Unmarshal(s.Input, &a); s.Name != "focus_window" {
		return s, true
	}
	ws, _ := d.sys.Windows()
	for _, w := range ws {
		if w.Class == a.Class {
			b, _ := json.Marshal(map[string]string{"action": "focus_window", "id": w.ID})
			return tool.Step{Name: s.Name, Input: b}, true
		}
	}
	return s, false
}
