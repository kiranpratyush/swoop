package agent

import (
	"encoding/json"
	"strings"
)

// Step is one action that can be repeated.
type Step struct {
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// Editor commands that mean something else the second time.
var toggles = map[string]bool{"comment": true, "terminal": true, "sidebar": true, "breakpoint": true, "zen": true, "run": true, "debug": true}

// Script returns the steps of the current request if repeating them would do the same
// thing again: only those that go by name rather than by place on screen, that are cheap
// to take back, and that all succeeded. Everything else returns nothing.
func (d *Desktop) Script() []Step {
	d.mu.Lock()
	script, spoilt := d.script, d.spoilt
	d.mu.Unlock()
	if spoilt {
		return nil
	}
	var out []Step
	for _, s := range script {
		var a struct{ Op, ID, Name, Command, Path string }
		if json.Unmarshal(s.Input, &a) != nil {
			return nil
		}
		switch s.Name {
		case "wait", "screenshot", "zoom", "cursor_position", "mouse_move":
			continue
		case "launch_app", "workspace", "monitor":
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
	ws, _ := d.hypr.Windows()
	for _, w := range ws {
		if w.Address == id {
			return w.Class
		}
	}
	return ""
}

// Resolve turns a stored step into one that can be done now.
func (d *Desktop) Resolve(s Step) (Step, bool) {
	var a struct{ Class string }
	if json.Unmarshal(s.Input, &a); s.Name != "focus_window" {
		return s, true
	}
	ws, _ := d.hypr.Windows()
	for _, w := range ws {
		if w.Class == a.Class {
			b, _ := json.Marshal(map[string]string{"action": "focus_window", "id": w.Address})
			return Step{s.Name, b}, true
		}
	}
	return s, false
}
