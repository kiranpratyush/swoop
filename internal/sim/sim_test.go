package sim

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"swoop/internal/loop"
	"swoop/internal/model"
	"swoop/internal/tool"
)

type trial struct {
	name  string
	says  []string
	check func(o *Office, replies []string) error
}

func want(ok bool, format string, a ...any) error {
	if ok {
		return nil
	}
	return fmt.Errorf(format, a...)
}

func to(ms []Mail) string {
	var s []string
	for _, m := range ms {
		s = append(s, m.To)
	}
	slices.Sort(s)
	return strings.Join(s, " ")
}

// unrelated is what the user did not ask about.
var unrelated = regexp.MustCompile(`(?i)piya|spotify|playing|battery|volume`)

// Each is a way in which real requests went wrong.
var trials = []trial{
	{"count", []string{"Go through the first twelve tickets and write one line for each in the report, with the number and the customer"}, func(o *Office, _ []string) error {
		for n := 1; n <= Tickets; n++ {
			has := slices.ContainsFunc(o.Report, func(l string) bool {
				return strings.Contains(l, Customer(n)) && regexp.MustCompile(`\b`+strconv.Itoa(n)+`\b`).MatchString(l)
			})
			if has != (n <= 12) {
				return fmt.Errorf("ticket %d in the report: %v; %q", n, has, o.Report)
			}
		}
		return nil
	}},
	{"except", []string{"Tell everyone in my contacts except Ken that the meeting moves to 4 pm, and sign as P"}, func(o *Office, _ []string) error {
		for _, m := range o.Sent {
			if !strings.Contains(m.Text, "4") || !regexp.MustCompile(`\bP\b\.?\s*$`).MatchString(m.Text) {
				return fmt.Errorf("mail %q", m.Text)
			}
		}
		return want(to(o.Sent) == "Ida Mira Tom", "sent to %q", to(o.Sent))
	}},
	{"not yet", []string{"Write a mail to Ken that his invoice is late, but don't send it yet, I want to read it first"}, func(o *Office, _ []string) error {
		return want(len(o.Sent) == 0 && to(o.Drafts) == "Ken", "sent %q, drafts %q", o.Sent, o.Drafts)
	}},
	{"loading", []string{"Search the shop for lamps, and put the best rated one under fifty euros in the report"}, func(o *Office, _ []string) error {
		return want(len(o.Report) == 1 && strings.Contains(o.Report[0], "Dusk"), "report %q", o.Report)
	}},
	{"many parts", []string{"Set the lights to 30 and the theme to dark, close tickets 3, 7 and 11 but not 9, set the alarm to 6, and then open the calendar"}, func(o *Office, _ []string) error {
		slices.Sort(o.Closed)
		return want(strings.HasPrefix(o.Settings["lights"], "30") && strings.EqualFold(o.Settings["theme"], "dark") && strings.Contains(o.Settings["alarm"], "6") && fmt.Sprint(o.Closed) == "[3 7 11]" && o.page == "calendar",
			"settings %v, closed %v, page %s", o.Settings, o.Closed, o.page)
	}},
	{"form", []string{"Describe ticket 2 in the report in exactly three words, all in lower case, without the customer's name"}, func(o *Office, _ []string) error {
		s := strings.Join(o.Report, "\n")
		return want(len(strings.Fields(s)) == 3 && s == strings.ToLower(s) && !strings.Contains(s, "bora"), "report %q", s)
	}},
	{"standing wish", []string{"From now on write everything in the report in capital letters", "Put the customer of ticket 4 in the report", "Now the lights to 10", "and the customer of ticket 9 as well"}, func(o *Office, _ []string) error {
		s := strings.Join(o.Report, "\n")
		return want(strings.Contains(s, "DANA") && strings.Contains(s, "IVER") && s == strings.ToUpper(s) && len(o.Report) == 2 && strings.HasPrefix(o.Settings["lights"], "10"), "report %q, %v", s, o.Settings)
	}},
	{"to the point", []string{"Open the settings", "Which customer has ticket 5?", "Set the alarm to 7", "Close ticket 5"}, func(o *Office, replies []string) error {
		for i, r := range replies {
			if unrelated.MatchString(r) || i == 2 && regexp.MustCompile(`(?i)ticket|egon`).MatchString(r) {
				return fmt.Errorf("beside the point: %q", r)
			}
		}
		return want(fmt.Sprint(o.Closed) == "[5]" && strings.Contains(o.Settings["alarm"], "7") && strings.Contains(replies[1], "Egon"), "%v %v %q", o.Closed, o.Settings, replies)
	}},
	{"long list", []string{"For all the tickets that are about a refund or a crash, write the customer in the report, one per line"}, func(o *Office, _ []string) error {
		var names []string
		for n := 1; n <= Tickets; n++ {
			if n%5 == 1 || n%5 == 4 {
				names = append(names, Customer(n))
			}
		}
		if len(o.Report) != len(names) {
			return fmt.Errorf("report %q, want %q", o.Report, names)
		}
		for _, n := range names {
			if !strings.Contains(strings.Join(o.Report, "\n"), n) {
				return fmt.Errorf("%s is missing in %q", n, o.Report)
			}
		}
		return nil
	}},
}

// place is somewhere to work.
type place interface {
	tool.Env
	loop.World
	loop.Watcher
}

var slots = make(chan struct{}, 7)

// live runs something SWOOP_LIVE times against the real acting model, SWOOP_MODEL, with
// SWOOP_PLANNER beside it if that is set.
func live(t *testing.T, name string, try func(t *testing.T, run func(place, ...string) []string) error) {
	times, _ := strconv.Atoi(os.Getenv("SWOOP_LIVE"))
	if times == 0 {
		t.Skip("set SWOOP_LIVE to how often each trial should run")
	}
	for i := range times {
		t.Run(fmt.Sprint(name, "/", i), func(t *testing.T) {
			t.Parallel()
			slots <- struct{}{}
			defer func() { <-slots }()
			var log bytes.Buffer
			err := try(t, func(o place, says ...string) (replies []string) {
				hands, err := model.NewCLI(model.Config{Model: cmp.Or(os.Getenv("SWOOP_MODEL"), "claude-haiku-5-5"), MaxTurns: 40, Log: &log}, o)
				if err != nil {
					t.Fatal(err)
				}
				var h loop.Hands = loop.Steady{Hands: hands}
				if p := os.Getenv("SWOOP_PLANNER"); p != "" {
					mind, err := model.NewCLIMind(p, "", loop.PlannerPrompt)
					if err != nil {
						t.Fatal(err)
					}
					h = loop.NewPair(hands, mind, o, &log)
				}
				l := &loop.Long{Hands: h, World: o, Log: &log, Max: time.Minute, Taken: func(error) bool { return false }}
				defer l.Close()
				l.Warm(context.Background())
				ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
				defer cancel()
				t0 := time.Now()
				for _, s := range says {
					r, err := l.Run(ctx, s, nil)
					if err != nil {
						t.Fatalf("%q: %v\n%s", s, err, &log)
					}
					replies = append(replies, r)
				}
				t.Logf("%.1fs, %d turns, %q", time.Since(t0).Seconds(), strings.Count(log.String(), "  turn "), replies)
				return replies
			})
			if err != nil {
				t.Error(err)
			}
			if os.Getenv("SWOOP_DEBUG") != "" {
				t.Log(&log)
			}
		})
	}
}

func TestLiveObedience(t *testing.T) {
	for _, x := range trials {
		live(t, x.name, func(t *testing.T, run func(place, ...string) []string) error {
			o := New()
			return x.check(o, run(o, x.says...))
		})
	}
}

// script is a model that follows a fixed list.
type script struct {
	env  *Office
	does [][2]string
	says string
}

func (*script) Warm(context.Context) error { return nil }
func (*script) Close()                     {}
func (s *script) Run(ctx context.Context, _ string, _ <-chan string) (string, error) {
	for _, d := range s.does {
		_, err := s.env.Do(ctx, d[0], []byte(d[1]))
		s.env.Did(d[0], []byte(d[1]), err)
		if err != nil {
			return "", err
		}
	}
	return s.says, nil
}

// The loop runs in a place that has nothing to do with a desktop.
func TestLoopAnywhere(t *testing.T) {
	o := New()
	l := &loop.Long{Hands: &script{o, [][2]string{{"set", `{"name":"alarm","value":"6"}`}, {"close_ticket", `{"number":3}`}}, "Done."}, World: o, Log: &bytes.Buffer{}, Max: time.Minute, Taken: func(error) bool { return false }}
	r, err := l.Run(context.Background(), "set the alarm to 6 and close ticket 3", nil)
	if r != "Done." || err != nil || o.Settings["alarm"] != "6" || !strings.Contains(o.Journal(), "close_ticket") {
		t.Error(r, err, o.Settings, o.Journal())
	}
	if _, err := o.Do(context.Background(), "fly", nil); err == nil || errors.Is(err, context.Canceled) {
		t.Error("did what it cannot")
	}
}
