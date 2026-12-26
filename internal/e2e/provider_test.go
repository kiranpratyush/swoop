//go:build linux

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The settings file can hand the acting to another provider, which gets its own key only,
// and tools it can understand.
func TestOtherProviderActs(t *testing.T) {
	w := paired(t, []reply{{calls: []call{{name: "left_click", input: submit}}}, {text: "Sent."}})
	conf := filepath.Dir(w.log) + "/.config/swoop"
	os.MkdirAll(conf, 0o700)
	os.WriteFile(conf+"/config", []byte("# mine\nexecutor = deepseek/deepseek-flash\n"), 0o600)
	for _, e := range w.env {
		if url, ok := strings.CutPrefix(e, "ANTHROPIC_BASE_URL="); ok {
			w.env = append(w.env, "DEEPSEEK_BASE_URL="+url, "DEEPSEEK_API_KEY=ds", "ANTHROPIC_BASE_URL=http://127.0.0.1:1")
			break
		}
	}
	out, _ := w.swoop("-planner", "off", "send it")
	if !strings.Contains(out, "\nSent.\n") || len(w.events("submit")) != 1 || len(w.asked) != 2 {
		t.Fatal("not done")
	}
	q := w.asked[0]
	if q.Model != "deepseek-flash" || q.key != "Bearer ds" || q.Thinking.Type != "disabled" {
		t.Errorf("model %q, key %q, thinking %q", q.Model, q.key, q.Thinking.Type)
	}
	names := map[string]bool{}
	for _, x := range q.Tools {
		if x.Type != "" || names[x.Name] {
			t.Errorf("tool %+v", x)
		}
		names[x.Name] = true
	}
	if !names["left_click"] || !names["type"] || !names["open_url"] {
		t.Errorf("tools %v", names)
	}
}
