package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swoop/internal/model"
)

func TestConfig(t *testing.T) {
	flags := func() (*flag.FlagSet, *string, *bool) {
		f := flag.NewFlagSet("", flag.ContinueOnError)
		m := f.String("model", "a", "")
		f.StringVar(m, "executor", *m, "")
		f.String("planner", "", "")
		f.String("advisor", "", "")
		f.String("triage", "", "")
		for _, k := range []string{"key-type", "key-mute", "key-stop"} {
			f.String(k, "", "")
		}
		f.Bool("record", false, "")
		f.Duration("patience", 0, "")
		return f, m, f.Bool("panel", true, "")
	}
	path := filepath.Join(t.TempDir(), "swoop", "config")
	f, m, _ := flags()
	if err := loadConfig(path, f); err != nil || *m != "a" {
		t.Error("a missing file must be fine", err)
	}
	if err := showConfig(&strings.Builder{}, path); err != nil {
		t.Fatal(err)
	}
	if err := loadConfig(path, f); err != nil || *m != "claude-haiku-5-5" {
		t.Error("the starter file must load", err, *m)
	}
	os.WriteFile(path, []byte("\n# x\nexecutor = b\npanel=false\n"), 0o600)
	f, m, panel := flags()
	if err := loadConfig(path, f); err != nil || *m != "b" || *panel {
		t.Error(err, *m, *panel)
	}
	if f.Parse([]string{"-model", "c"}); *m != "c" {
		t.Error("the command line must win")
	}
	for _, bad := range []string{"nonsense", "plannr = x", "panel = maybe"} {
		os.WriteFile(path, []byte("\n"+bad), 0o600)
		if err := loadConfig(path, f); err == nil || !strings.Contains(err.Error(), "config:2") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestUsageReport(t *testing.T) {
	now := time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC)
	var es []entry
	for i := range 31 { // one request a minute for half an hour, then a lone one a week earlier
		es = append(es, entry{At: now.Add(time.Duration(i-40) * time.Minute), Cost: map[string]float64{"x": 0.01}})
	}
	es = append([]entry{{At: now.Add(-200 * time.Hour), Cost: map[string]float64{"y": 1}}, {At: now}}, es...)
	es[len(es)-1].Limits = &model.Limits{Hours5: 0.65, Week: 0.4}
	var b strings.Builder
	usageReport(&b, es, now)
	for _, want := range []string{"last 24 h 31 30m0s 0.31$", "all 32", "10 hours come to about 26.20$", "65% of the 5-hour limit and 40%"} {
		if !strings.Contains(strings.Join(strings.Fields(b.String()), " "), want) {
			t.Errorf("no %q in\n%s", want, b.String())
		}
	}
}
