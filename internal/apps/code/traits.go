package code

import (
	"encoding/json"

	"swoop/internal/tool"
)

// Editor commands that mean something else the second time.
var toggles = map[string]bool{"comment": true, "terminal": true, "sidebar": true, "breakpoint": true, "zen": true, "run": true, "debug": true}

func (*Code) Traits() tool.Traits {
	return tool.Traits{Again: func(in json.RawMessage) (json.RawMessage, tool.Repeat) {
		var a struct{ Op, Name string }
		if json.Unmarshal(in, &a) != nil || a.Op != "open" && (a.Op != "command" || toggles[a.Name]) {
			return nil, tool.Never
		}
		return in, tool.Always
	}}
}
