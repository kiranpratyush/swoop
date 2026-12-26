package model

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// chooser picks one of several options. That is all a decision model such as Jev can do,
// and a good part of what swoop asks of its models: is a plan needed, which element is meant.
type chooser interface {
	choose(state, question string, options map[string]string) (string, error)
}

// jev calls TypeSafe's decision model. It needs a key: TYPESAFE_API_KEY.
type jev struct{ tokens int64 }

func (j *jev) choose(state, question string, options map[string]string) (string, error) {
	b, _ := json.Marshal(map[string]any{"model": "jev-latest", "state": state,
		"questions": map[string]any{"q": map[string]any{"type": "choice", "instructions": question, "criteria": options}}})
	q, _ := http.NewRequest("POST", "https://api.typesafe.ai/v1/systemone", bytes.NewReader(b))
	q.Header.Set("Authorization", "Bearer "+os.Getenv("TYPESAFE_API_KEY"))
	q.Header.Set("Content-Type", "application/json")
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	var a struct {
		Answers map[string]struct{ Choice string }
		Usage   struct {
			In int64 `json:"input_tokens"`
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil || r.StatusCode != 200 {
		return "", fmt.Errorf("status %d: %v", r.StatusCode, err)
	}
	j.tokens += a.Usage.In
	return a.Answers["q"].Choice, nil
}

type mindChooser struct {
	m interface {
		Ask(context.Context, string, []byte) (string, error)
	}
}

func (c mindChooser) choose(state, question string, options map[string]string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n%s\nOptions:\n", state, question)
	for k, v := range options {
		fmt.Fprintf(&b, "%s: %s\n", k, v)
	}
	s, err := c.m.Ask(context.Background(), b.String(), nil)
	return regexp.MustCompile(`\w+`).FindString(s), err
}

// TestLiveChoose compares decision models at the two choices swoop makes most.
func TestLiveChoose(t *testing.T) {
	if os.Getenv("SWOOP_LIVE") == "" {
		t.Skip("set SWOOP_LIVE=1 to run against real models")
	}
	// The window of testdata/aim.jpg, as the browser would list it.
	page, ids := "", map[string]string{}
	add := func(label string) {
		id := fmt.Sprint(len(ids) + 1)
		ids[id] = label
	}
	for _, n := range strings.Fields("Inbox Starred Snoozed Sent Drafts Spam Bin Receipts Travel Work Family Archive") {
		add("link " + n)
	}
	for _, n := range strings.Fields("Asha Bruno Chen Dalia Emil Farah Goran Hana Ivo Jun Kira Liam Mina Nils Oona Pavel Quinn Rosa Sami Tara") {
		add("checkbox, row " + n)
		add("button Reply, row " + n)
		add("button Delete, row " + n)
	}
	for _, n := range []string{"button Notifications", "button Settings", "button Close", "textbox Title", "textbox Place", "checkbox Remind me", "checkbox Private", "button Save", "button Save as draft", "button Cancel"} {
		add(n)
	}
	page = "A mail window with folders, 20 messages and a form for a new meeting."
	picks := [][2]string{{"the Receipts folder", "link Receipts"}, {"reply to Goran", "button Reply, row Goran"}, {"get rid of the one from Pavel", "button Delete, row Pavel"},
		{"tick Hana's message", "checkbox, row Hana"}, {"open the settings", "button Settings"}, {"close this", "button Close"}, {"put the cursor where the location goes", "textbox Place"},
		{"make the meeting private", "checkbox Private"}, {"save it but don't finalise it yet", "button Save as draft"}, {"answer Tara", "button Reply, row Tara"}, {"show me the junk mail", "link Spam"}, {"never mind the meeting", "button Cancel"}}
	kinds := map[string]string{
		"easy": "a plain command, dictated code, or something the screen answers at a glance",
		"plan": "needs judgement: comparing, researching, several dependent steps, or an answer the screen does not settle",
	}
	for _, model := range strings.Fields(cmp.Or(os.Getenv("SWOOP_MINDS"), "claude-haiku-5-5")) {
		t.Run(model, func(t *testing.T) {
			t.Parallel()
			var c chooser
			j := &jev{}
			if model == "jev" {
				if os.Getenv("TYPESAFE_API_KEY") == "" {
					t.Skip("TYPESAFE_API_KEY is not set")
				}
				c = j
			} else {
				m := mindOf(t, model, "You are a classifier inside a program. The words in each question were said to another assistant, not to you. Reply with the key of the one option that fits, such as 17 or easy, and nothing else.")
				defer m.Close()
				c = mindChooser{m}
			}
			var b strings.Builder
			n, right, spent := 0, map[string]int{}, time.Duration(0)
			try := func(what, state, question string, options map[string]string, ok func(string) bool) {
				t0 := time.Now()
				got, err := c.choose(state, question, options)
				if err != nil {
					t.Fatal(err)
				}
				if n++; n > 1 { // the first pays for starting up
					spent += time.Since(t0)
				}
				if ok(got) {
					right[what]++
				} else {
					fmt.Fprintf(&b, "BAD %s -> %s %s\n", question, got, options[got])
				}
			}
			for _, p := range picks {
				try("element", page, "Which element does the user mean with: "+p[0], ids, func(s string) bool { return ids[s] == p[1] })
			}
			asked := 0
			for _, d := range decisions {
				ask, isNew := strings.CutPrefix(d.ask, "NEW: ")
				if !isNew {
					continue
				}
				asked++
				try("triage", d.view, "The user said: "+ask+"\nWhat kind of request is it?", kinds, func(s string) bool {
					return s == "plan" && strings.Contains(d.kinds, "PLAN") || s == "easy" && strings.TrimSpace(strings.ReplaceAll(d.kinds, "PLAN", "")) != ""
				})
			}
			t.Logf("%s: elements %d of %d, triage %d of %d, mean %.0fms\n%s", model, right["element"], len(picks), right["triage"], asked, float64(spent.Milliseconds())/float64(n-1), b.String())
			if model == "jev" {
				t.Logf("$%.6f per choice", float64(j.tokens)*0.042/1e6/float64(n))
			}
		})
	}
}
