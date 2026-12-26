package model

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
	if _, copilot := Copilot(model); copilot {
		return model, client, false, nil // its CLI has the key
	}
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
