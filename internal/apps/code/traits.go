package code

import (
	"encoding/json"

	"swoop/internal/tool"
)

// Editor commands that mean something else the second time.
var toggles = map[string]bool{"comment": true, "terminal": true, "sidebar": true, "breakpoint": true, "zen": true, "run": true, "debug": true}

// Editor commands that run what is in the project, which the model may just have written.
var runs = map[string]string{"run": "Run the program", "debug": "Run the program in the debugger", "run_tests": "Run all tests", "run_test_here": "Run the test at the cursor"}

func ask(in json.RawMessage) (*tool.Request, error) {
	var a struct{ Op, Name string }
	if err := json.Unmarshal(in, &a); err != nil {
		return nil, err
	}
	if what := runs[a.Name]; a.Op == "command" && what != "" {
		return &tool.Request{Title: "Run code from the open project", Text: what, Place: "VS Code"}, nil
	}
	return nil, nil
}

func (*Code) Traits() tool.Traits {
	return tool.Traits{Ask: ask, Again: func(in json.RawMessage) (json.RawMessage, tool.Repeat) {
		var a struct{ Op, Name string }
		if json.Unmarshal(in, &a) != nil || a.Op != "open" && (a.Op != "command" || toggles[a.Name]) {
			return nil, tool.Never
		}
		return in, tool.Always
	}}
}
