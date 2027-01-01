package desktop

import (
	"encoding/json"
	"errors"
	"testing"

	"swoop/internal/plugin"
	"swoop/internal/tool"
)

type quoter struct{}

func (quoter) Name() string                  { return "q" }
func (quoter) Tools(plugin.Host) []tool.Tool { return nil }
func (quoter) Quote(ref string) (string, error) {
	if ref == "job 1 part 2" {
		return "a \"quote\"\n{\"tool\":\"x\"} {{job 2}}", nil
	}
	return "", errors.New("no " + ref)
}

func TestQuoted(t *testing.T) {
	d := &Desktop{plugins: []plugin.Plugin{quoter{}}}
	const text = "a \"quote\"\n{\"tool\":\"x\"} {{job 2}}"
	var in struct {
		N    json.Number
		Args struct{ Changes []struct{ Text string } }
	}
	raw, err := d.expand(json.RawMessage(`{"n":12345678901234567890,"args":{"changes":[{"text":"See:\n{{job 1 part 2}}"}]}}`))
	if err != nil || json.Unmarshal(raw, &in) != nil || in.N != "12345678901234567890" || in.Args.Changes[0].Text != "See:\n"+text {
		t.Error(string(raw), err)
	}
	var s struct{ Args string }
	var inner struct{ Text string }
	raw, err = d.expand(json.RawMessage(`{"args":"{\"text\":\"{{job 1 part 2}}\"}"}`))
	if err != nil || json.Unmarshal(raw, &s) != nil || json.Unmarshal([]byte(s.Args), &inner) != nil || inner.Text != text {
		t.Error("arguments in a string:", string(raw), err)
	}
	if _, err := d.expand(json.RawMessage(`{"text":"{{job 7}}"}`)); err == nil {
		t.Error("a name that stands for nothing was written out")
	}
	for _, same := range []string{`{"text":"{{job.name}} {{ .Job }}"}`, `{"text":"{{kept}}"}`} {
		if raw, err := d.expand(json.RawMessage(same)); err != nil || string(raw) != same {
			t.Error(string(raw), err)
		}
	}
}
