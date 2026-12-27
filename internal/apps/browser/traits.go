package browser

import (
	"encoding/json"

	"swoop/internal/tool"
)

func (*Browser) Traits() tool.Traits {
	return tool.Traits{Page: func(in json.RawMessage) bool {
		var a struct{ Op string }
		return json.Unmarshal(in, &a) == nil && a.Op == "new_tab"
	}}
}
