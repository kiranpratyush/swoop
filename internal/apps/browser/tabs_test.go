package browser

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"swoop/internal/apps"
)

// A tab that is asleep or asks before closing must not hold up work on the others.
func TestTabs(t *testing.T) {
	b, srv := open(t)
	ctx := context.Background()
	do := func(in string, limit time.Duration) (string, error) {
		t.Helper()
		t0 := time.Now()
		s, err := b.Do(ctx, json.RawMessage(in))
		d := time.Since(t0)
		t.Logf("%5dms %s -> %.200s %v", d.Milliseconds(), in, s, err)
		if d > limit {
			t.Errorf("%s took %v", in, d)
		}
		return s, err
	}
	page := func(q string) string { return `{"op":"new_tab","url":"` + srv + q + `"}` }
	do(page("/next"), 2*time.Second)
	do(page("/asleep"), 2*time.Second)
	if err := b.c.call(ctx, b.sessions[b.tab], "Page.setWebLifecycleState", map[string]any{"state": "frozen"}, nil); err != nil {
		t.Fatal(err)
	}
	do(page("/guarded"), 2*time.Second)
	do(`{"op":"press","key":"Tab"}`, 2*time.Second) // pages may only ask once they have been used
	do(page("/last"), 2*time.Second)
	do(page("/busy"), 3*time.Second)
	do(`{"op":"tab","query":"Last"}`, time.Second)
	if s, _ := do(`{"op":"tabs"}`, time.Second); strings.Count(s, "\n") != 5 {
		t.Errorf("tabs: %q", s)
	}
	do(`{"op":"close_tab"}`, time.Second)
	if s, err := do(`{"op":"tab","query":"Second"}`, time.Second); err != nil || !strings.Contains(s, "Second") {
		t.Error("could not switch after closing a tab")
	}
	do(`{"op":"tab","query":"Busy"}`, 2*time.Second)
	do(`{"op":"tab","query":"Second"}`, time.Second)
	if _, err := do(`{"op":"close_tab","query":"e"}`, time.Second); err == nil {
		t.Error("closed one of several without knowing which")
	}
	do(`{"op":"close_tab","query":"Asleep"}`, time.Second)
	do(`{"op":"close_others","query":"Apply"}`, 2*time.Second)
	if s, _ := do(`{"op":"tabs"}`, time.Second); !strings.HasPrefix(s, "Apply") {
		t.Errorf("left: %q", s)
	}
	if s := b.Describe(ctx, apps.Window{Class: "brave-browser", Title: "Apply - Brave"}); !strings.Contains(s, "Application") {
		t.Errorf("the tab that was kept is not shown: %q", s)
	}
}
