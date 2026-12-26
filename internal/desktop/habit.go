package desktop

import (
	"encoding/json"
	"strings"

	"swoop/internal/tool"
)

// Editor commands that mean something else the second time.
var toggles = map[string]bool{"comment": true, "terminal": true, "sidebar": true, "breakpoint": true, "zen": true, "run": true, "debug": true}

// Script returns the steps of the current request if repeating them would do the same
// thing again: only those that go by name rather than by place on screen, that are cheap
// to take back, and that all succeeded. Everything else returns nothing.
func (d *Desktop) Script() []tool.Step {
	var out []tool.Step
	for _, s := range d.Diary.Script() {
		var a struct{ Op, ID, Name, Command, Path string }
		if json.Unmarshal(s.Input, &a) != nil {
			return nil
		}
		switch s.Name {
		case "wait", "screenshot", "zoom", "cursor_position", "mouse_move":
			continue
		case "launch_app", "workspace", "monitor", "adjust":
		case "omarchy":
			if strings.Contains(a.Command, "toggle") || strings.Contains(a.Command, "system") || strings.Contains(a.Command, "reminder") {
				return nil
			}
		case "window":
			if a.Op == "close" || a.ID != "" {
				return nil
			}
		case "focus_window": // ids do not last; the class does
			class := d.classOf(a.ID)
			if class == "" {
				return nil
			}
			b, _ := json.Marshal(map[string]string{"action": "focus_window", "class": class})
			s.Input = b
		case "code":
			if a.Op != "open" && (a.Op != "command" || toggles[a.Name]) {
				return nil
			}
		default:
			return nil
		}
		if out = append(out, s); len(out) > 4 {
			return nil
		}
	}
	return out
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
