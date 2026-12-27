package plugin

import (
	"context"
	"encoding/json"

	"swoop/internal/apps"
	"swoop/internal/tool"
)

// appTool offers a program with an interface of its own as a tool.
type appTool struct{ apps.App }

func (a appTool) About() string      { return "See the instructions about " + a.Name() + "." }
func (a appTool) Required() []string { return nil }
func (a appTool) Do(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	text, err := a.App.Do(ctx, raw)
	if text == "" {
		text = "OK"
	}
	return tool.Result{Text: text}, err
}
