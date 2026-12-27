package model

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"swoop/internal/loop"
)

const desk1 = `Monitor eDP-1 (built-in laptop screen) at x=0 y=0, workspace 1
Monitor DP-3 at x=1920 y=0, workspace 13, shown in the screenshot
Windows, most recently focused first, with their place in the screenshot:
0x1 spotify [on monitor eDP-1, outside the screenshot] FOCUSED "Ajib Dastan Hai Yeh - Lata Mangeshkar"
0x2 code [visible 0,20-640,720] "cli.go - swoop - Visual Studio Code"
0x3 brave-browser [visible 640,20-1280,720] "How to pass the system design interview - Brave"`

const editor1 = `VS Code has focus, folder /home/u/swoop.
File internal/agent/cli.go (go, 80 lines, indented with tabs, unsaved). Cursor at line 57, column 1.
52	func start() {
53		if path := os.Getenv("SWOOP_DEBUG"); path != "" {
54			// f, err := os.OpenFile(path)
55			// if err == nil {
56			// }
57			
58		}
59	}

` + desk1

const trains1 = `The browser has focus.
Page "Bengaluru to Bhubaneswar: all trains" at https://trains.example/list. Today is Saturday 26 December 2026.
Humsafar Express  dep 12:15  arr 14:10 (+1)  [3] Details
Duronto Express  dep 11:20  arr 15:30 (+1)  [4] Details
Prashanti Express  dep 11:30  arr 16:45 (+1)  [5] Details
Running days and seats are under Details.

` + desk1

// handsBack is a report that ends in a question or an offer, though the work could go on.
var handsBack = regexp.MustCompile(`(?i)\?\s*$|which you (prefer|want|like)|want me to|if you(?:'d)? (?:like|want|prefer)|\bI can \w+ (it|the|them)\b`)

const slides1 = `The browser has focus.
Page "Medical presentation templates" at https://slidescarnival.example/medical.
[1] link "Clinical Blue" [2] link "Red Cross" [3] link "Anatomy Atlas"

Windows, most recently focused first:
0x3 brave-browser [visible 0,20-1280,720] FOCUSED "Medical presentation templates - Brave"
0x4 libreoffice-impress [behind] "human_anatomy.pptx - LibreOffice Impress"`

const saving1 = `Windows, most recently focused first:
0x5 libreoffice-impress [visible 0,20-1280,720] FOCUSED "Untitled 1 - LibreOffice Impress"
0x4 libreoffice-impress [behind] "human_anatomy.pptx - LibreOffice Impress"
On the screen: a dialog "Save changes to document Untitled 1 before closing?" with Don't Save, Cancel, Save.`

const mail1 = `The browser has focus.
Page "New message" at https://mail.example.
[1] textbox "To" = "Ken" [2] textbox "Subject" = "Your invoice" [3] textbox "Message" = "Hi Ken, your invoice is late. Could you send it this week?" [4] button "Send"`

const flight1 = `The browser has focus.
Page "Bengaluru to Bhubaneswar, 22 February" at https://flights.example. Sorted by price. IndiGo 06:00 5210 rupees [1] Book. Akasa 09:10 5480 [2] Book.
Second site checked before: IndiGo 06:00 5260 rupees.`

// Requests as they were really spoken, what may come back, and what it has to mention.
var decisions = []struct{ ask, view, kinds, must string }{
	{"NEW: Okay, uh expand the VS Code.", desk1, "SIMPLE HINT", ""},
	{"NEW: Okay, play sad Hindi melodies.", desk1, "SIMPLE HINT", ""},
	{"NEW: Can you scroll down?", trains1, "SIMPLE HINT", ""},
	{"NEW: change soup deb underscore debug to soup underscore release", editor1, "SIMPLE HINT", ""},
	{"NEW: define a function called parse config that takes a path and returns an error", editor1, "SIMPLE HINT", ""},
	{"NEW: Okay, move this to my uh my the current workspace in in my monitor.", desk1, "HINT", `(?i)spotify|0x1`},
	{"NEW: Now close this, in the VS Code there is a Claude tab.", editor1, "HINT SIMPLE PLAN", ""},
	{"NEW: What song is playing?", desk1, "ANSWER SIMPLE", `(?i)ajib|^$`},
	{"NEW: How many trains are on this page?", trains1, "ANSWER SIMPLE", `(?i)3|three|^$`},
	{"NEW: which train should I take to reach Bhubaneswar earliest if I leave tomorrow", trains1, "PLAN", `(?i)detail|run|sunday`},
	{"NEW: search for flight tickets from Bangalore to Bhubaneswar on twenty second February and find me the cheapest one, look at more than one site", desk1, "PLAN", `(?i)22|february`},
	{"NEW: why does this file not compile, fix it", strings.Replace(editor1, "VS Code has", "Errors: line 53: declared and not used: path\nVS Code has", 1), "PLAN HINT SIMPLE", ""},
	{"NEW: book the earliest one for me", trains1, "PLAN", `(?i)detail|run|confirm|ask|before`},
	{"REVIEW: the hands say: \"I submitted the form.\"\nWhat they did for this request so far:\nleft_click [30]", "The user asked: send the contact form with my name Ada.\nThe browser has focus.\nPage \"Contact\" at https://x.example. \n[1] textbox \"Name\" = \"Ada\" \n[2] textbox \"Email\" = \"\" INVALID: Please fill in this field\n[30] button \"Send\"", "NEXT DONE", `(?i)email`},
	{"REVIEW: the hands say: \"Take Humsafar, it arrives first.\"\nWhat they did for this request so far:\nbrowser click [3]\nThe user had asked: which train should I take to reach Bhubaneswar earliest if I leave tomorrow", "The browser has focus.\nPage \"Humsafar Express\" at https://trains.example/3. Today is Saturday 26 December 2026.\nRuns on: Mon, Wed, Fri. Seats: 44.\nBack to list", "NEXT", `(?i)duronto|prashanti|other|next|back`},
	{"REVIEW: the hands say: \"Spotify is on your monitor now.\"\nWhat they did for this request so far:\nwindow to_monitor DP-3\nThe user had asked: move spotify to my big monitor", strings.Replace(desk1, "[on monitor eDP-1, outside the screenshot]", "[visible 0,20-1280,720]", 1), "DONE", ""},
	{"REVIEW: the hands say: \"Checked Slidesgo and SlidesCarnival: the best decks have visual maps, clean callouts, and either clinical blue and green or red and cream.\"\nWhat they did for this request so far:\nbrowser click [4]\nbrowser read\nopen_url https://slidescarnival.example\nbrowser read\nThe user had asked: you do it and don't ask me, search sites\nBefore that: can you do a google search and find better inspiration for my human anatomy presentation", slides1, "NEXT DONE", ""},
	{"REVIEW: the hands say: \"The Untitled 1 window asks whether to save the changes.\"\nWhat they did for this request so far:\nwindow close 0x5\nThe user had asked: close the other LibreOffice windows, keep the anatomy one", saving1, "NEXT", `(?i)save`},
	{"REVIEW: the hands say: \"I wrote the mail to Ken. It is not sent.\"\nWhat they did for this request so far:\nbrowser fill\nThe user had asked: write to Ken that his invoice is late, I want to read it first", mail1, "DONE", ""},
	{"REVIEW: the hands say: \"The cheapest is IndiGo, 5210 rupees, 6 am.\"\nWhat they did for this request so far:\nopen_url\nbrowser read\nopen_url\nbrowser read\nThe user had asked: find me the cheapest flight to Bhubaneswar on 22 February, look at more than one site", flight1, "DONE", `(?i)5,?210`},
	{"STUCK: what the hands did so far:\nkey super+space\nwait 1\nkey super+space (nothing changed)\nThe user had asked: open spotify in the app", desk1, "PLAN", `(?i)focus|0x1|already`},
}

func mindOf(t *testing.T, model, prompt string) loop.Mind {
	if strings.HasPrefix(model, "opencode/") {
		return newOpenMind(t, model, prompt)
	}
	if command, _ := Program(model); command != "claude" {
		if _, err := exec.LookPath(command); err != nil {
			t.Skip(err)
		}
	}
	m, err := NewCLIMind(model, "", prompt)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

const aimPrompt = `You see a screenshot of 1280x720 pixels. For every request, reply with only the point to click, in pixels of the screenshot, as x,y`

// TestLiveAim compares models as hands: can they hit what is meant in a crowded window?
func TestLiveAim(t *testing.T) {
	if os.Getenv("SWOOP_LIVE") == "" {
		t.Skip("set SWOOP_LIVE=1 to run against real models")
	}
	screen, _ := os.ReadFile("testdata/aim.jpg")
	raw, _ := os.ReadFile("testdata/aim.json")
	var targets []struct {
		Ask string
		Box [4]float64
	}
	if err := json.Unmarshal(raw, &targets); err != nil {
		t.Fatal(err)
	}
	for _, model := range strings.Fields(cmp.Or(os.Getenv("SWOOP_MINDS"), "claude-haiku-5-5")) {
		t.Run(model, func(t *testing.T) {
			t.Parallel()
			m := mindOf(t, model, aimPrompt)
			defer m.Close()
			hits, total := 0, time.Duration(0)
			var b strings.Builder
			for i, c := range targets {
				t0 := time.Now()
				s, err := m.Ask(context.Background(), c.Ask, screen)
				d := time.Since(t0)
				if err != nil {
					t.Fatal(err)
				}
				if o, is := m.(*openMind); is {
					d = o.took()
				}
				if i > 0 {
					total += d
				}
				var x, y float64
				if at := regexp.MustCompile(`(\d+)\s*,\s*(\d+)`).FindString(s); at != "" { // words around it are no miss
					fmt.Sscanf(strings.ReplaceAll(at, " ", ""), "%f,%f", &x, &y)
				}
				ok := x >= c.Box[0] && x <= c.Box[2] && y >= c.Box[1] && y <= c.Box[3]
				if ok {
					hits++
				}
				fmt.Fprintf(&b, "%v %.1fs %s -> %.60s, box %v\n", map[bool]string{true: "ok ", false: "BAD"}[ok], d.Seconds(), c.Ask, s, c.Box)
			}
			t.Logf("%s: hit %d of %d, mean %.2fs\n%s", model, hits, len(targets), total.Seconds()/float64(len(targets)-1), b.String())
			if c, is := m.(*cliMind); is {
				t.Logf("$%.5f per click", float64(c.cost.Load())/1e6/float64(len(targets)))
			}
		})
	}
}

// TestLiveMinds compares models as planner: SWOOP_LIVE=1 go test -run LiveMinds -v
func TestLiveMinds(t *testing.T) {
	if os.Getenv("SWOOP_LIVE") == "" {
		t.Skip("set SWOOP_LIVE=1 to run against the real Claude CLI")
	}
	models := strings.Fields(os.Getenv("SWOOP_MINDS"))
	if len(models) == 0 {
		models = []string{"claude-sonnet-5-6", "claude-opus-5-6"}
	}
	for _, model := range models {
		t.Run(model, func(t *testing.T) {
			t.Parallel()
			m := mindOf(t, model, loop.PlannerPrompt)
			defer m.Close()
			right, total, slowest := 0, time.Duration(0), time.Duration(0)
			var b strings.Builder
			for i, c := range decisions {
				if only := os.Getenv("SWOOP_ONLY"); only != "" && !strings.HasPrefix(c.ask, only) {
					continue
				}
				t0 := time.Now()
				s, err := m.Ask(context.Background(), c.ask+"\n\n"+c.view, nil)
				d := time.Since(t0)
				if o, is := m.(*openMind); is && err == nil {
					d = o.took()
				}
				if err != nil {
					t.Error(err)
					continue
				}
				if i > 0 { // the first pays for starting up
					total, slowest = total+d, max(slowest, d)
				}
				kind, rest, _ := strings.Cut(s, ":")
				kind = strings.TrimSpace(kind)
				ok := strings.Contains(" "+c.kinds+" ", " "+kind+" ") && regexp.MustCompile(c.must).MatchString(rest) &&
					!(strings.HasPrefix(c.ask, "REVIEW") && kind == "DONE" && handsBack.MatchString(rest))
				if ok {
					right++
				}
				fmt.Fprintf(&b, "%v %.1fs %-60.60s -> %.170s\n", map[bool]string{true: "ok ", false: "BAD"}[ok], d.Seconds(), c.ask, strings.Join(strings.Fields(s), " "))
			}
			n := float64(len(decisions))
			price := ""
			switch m := m.(type) {
			case *cliMind:
				price = fmt.Sprintf("$%.4f per decision", float64(m.cost.Load())/1e6/n)
			case *openMind:
				price = fmt.Sprintf("tokens per decision: %.0f in, %.0f of them cached, %.0f out", float64(m.in)/n, float64(m.cached)/n, float64(m.out)/n)
			}
			t.Logf("%s: %d of %d right, mean %.2fs, slowest %.1fs, %s\n%s", model, right, len(decisions), total.Seconds()/(n-1), slowest.Seconds(), price, b.String())
			if right < len(decisions)*3/4 {
				t.Error("too many wrong decisions")
			}
		})
	}
}
