package agent

import (
	"cmp"
	"fmt"
	"os"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Services other than Anthropic that speak its Messages format.
var providers = map[string]struct{ url, key string }{
	"deepseek":   {"https://api.deepseek.com/anthropic", "DEEPSEEK_API_KEY"},
	"openrouter": {"https://openrouter.ai/api", "OPENROUTER_API_KEY"},
}

// Elsewhere splits a model written as provider/model, such as deepseek/deepseek-flash,
// into the model's own name and a client for that provider. A plain name is Claude: ok is
// false. The key comes from the environment and only ever goes to that provider.
func Elsewhere(model string) (name string, client anthropic.Client, ok bool, err error) {
	who, name, ok := strings.Cut(model, "/")
	if !ok {
		return model, client, false, nil
	}
	p, known := providers[who]
	if !known {
		return "", client, true, fmt.Errorf("unknown provider %q in model %q; have deepseek and openrouter", who, model)
	}
	key := os.Getenv(p.key)
	if key == "" {
		return "", client, true, fmt.Errorf("model %q needs %s to be set", model, p.key)
	}
	url := cmp.Or(os.Getenv(strings.ToUpper(who)+"_BASE_URL"), p.url)
	return name, anthropic.NewClient(option.WithoutEnvironmentDefaults(), option.WithBaseURL(url), option.WithAuthToken(key)), true, nil
}

func isClaude(model string) bool { return strings.HasPrefix(model, "claude") }

// inputs of the mouse and keyboard actions, for models that do not know Anthropic's own
// computer toolset.
var actions = [][]string{
	{"left_click", "coordinate", "text"}, {"right_click", "coordinate"}, {"middle_click", "coordinate"},
	{"double_click", "coordinate"}, {"triple_click", "coordinate"}, {"mouse_move", "coordinate"},
	{"left_click_drag", "start_coordinate", "coordinate"},
	{"scroll", "coordinate", "scroll_direction", "scroll_amount"},
	{"type", "text"}, {"key", "text", "repeat"}, {"hold_key", "text", "duration"},
	{"wait", "duration"}, {"zoom", "region"},
}

var optional = map[string]bool{"left_click text": true, "scroll coordinate": true, "key repeat": true}

func plainTools() []anthropic.ToolUnionParam {
	all := actTool(nil)["inputSchema"].(map[string]any)["properties"].(map[string]any)["actions"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	var out []anthropic.ToolUnionParam
	for _, a := range actions {
		props, required := map[string]any{}, []string{}
		for _, in := range a[1:] {
			props[in] = all[in]
			if !optional[a[0]+" "+in] {
				required = append(required, in)
			}
		}
		out = append(out, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{Name: a[0],
			Description: anthropic.String("Coordinates are pixels in the latest full screenshot."),
			InputSchema: anthropic.ToolInputSchemaParam{Properties: props, Required: required}}})
	}
	return out
}
