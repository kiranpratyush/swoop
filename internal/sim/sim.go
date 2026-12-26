// Package sim is a small office that exists only as text: tickets, mail, a report, a shop
// and some settings. It shows that the loop and the models run in any tool.Env, and lets
// their obedience be measured in seconds, without a screen.
package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"swoop/internal/loop"
	"swoop/internal/tool"
)

type Mail struct{ To, Text string }

type Office struct {
	*tool.Diary
	mu sync.Mutex

	Report   []string
	Sent     []Mail
	Drafts   []Mail
	Settings map[string]string
	Closed   []int

	page    string // what is open
	from    int    // the first line shown
	found   []string
	loading int // looks until search results are there
	last    string
	told    tool.Told
	tools   []tool.Tool
}

var customers = []string{"Abel", "Bora", "Cyra", "Dana", "Egon", "Fara", "Gino", "Hana", "Iver", "Juno", "Kaya", "Liam", "Mona", "Nils", "Oona", "Pavo", "Quin", "Rhea"}
var troubles = []string{"cannot log in", "wants a refund", "lost a parcel", "asks for an invoice", "reports a crash"}

// Customer is who wrote ticket n, which only the open ticket shows.
func Customer(n int) string { return customers[n-1] }

const Tickets = 18

type shopItem struct {
	name   string
	price  int
	rating float64
}

var lamps = []shopItem{{"Luma One", 35, 4.1}, {"Glow Max", 89, 4.9}, {"Orb Mini", 19, 3.8}, {"Halo Desk", 48, 4.6}, {"Beam Pro", 52, 4.8}, {"Dusk", 27, 4.7}, {"Nova", 44, 4.4}}

var _ tool.Env = (*Office)(nil)
var _ loop.World = (*Office)(nil)

func New() *Office {
	o := &Office{Diary: tool.NewDiary(), Settings: map[string]string{"lights": "80", "theme": "light", "alarm": "8", "language": "English"}, page: "tickets"}
	type args struct {
		Name, To, Text, Query, Value string
		Number                       int
	}
	add := func(name, about string, do func(args) (string, error), in ...tool.Input) {
		o.tools = append(o.tools, tool.New(name, about, "", func(_ context.Context, a args) (tool.Result, error) {
			o.mu.Lock()
			defer o.mu.Unlock()
			s, err := do(a)
			if s == "" {
				s = "OK"
			}
			return tool.Result{Text: s}, err
		}, in...))
	}
	add("open", "Open a page: tickets, report, mail, shop, settings, calendar.", func(a args) (string, error) {
		switch a.Name {
		case "tickets", "report", "mail", "shop", "settings", "calendar":
			o.page, o.from = a.Name, 0
			return "", nil
		}
		return "", fmt.Errorf("no page %q", a.Name)
	}, tool.Str("name", "the page"))
	add("ticket", "Open one ticket.", func(a args) (string, error) {
		if a.Number < 1 || a.Number > Tickets {
			return "", fmt.Errorf("no ticket %d", a.Number)
		}
		o.page = fmt.Sprint("ticket ", a.Number)
		return fmt.Sprintf("Ticket %d: %s %s.", a.Number, Customer(a.Number), troubles[a.Number%len(troubles)]), nil
	}, tool.Int("number", "its number"))
	add("close_ticket", "Mark a ticket as done.", func(a args) (string, error) {
		if a.Number < 1 || a.Number > Tickets {
			return "", fmt.Errorf("no ticket %d", a.Number)
		}
		o.Closed = append(o.Closed, a.Number)
		o.page, o.from = fmt.Sprint("ticket ", a.Number), 0
		return "", nil
	}, tool.Int("number", "its number"))
	add("more", "Scroll the open page on to its next lines.", func(args) (string, error) { o.from += 5; return "", nil })
	add("write", "Add lines to the end of the report.", func(a args) (string, error) {
		o.Report = append(o.Report, strings.Split(strings.TrimSpace(a.Text), "\n")...)
		o.page, o.from = "report", max(0, len(o.Report)-5)
		return "", nil
	}, tool.Str("text", "the text"))
	add("clear_report", "Empty the report.", func(args) (string, error) { o.Report, o.page, o.from = nil, "report", 0; return "", nil })
	mail := []tool.Input{tool.Str("to", "one person"), tool.Str("text", "the text")}
	add("send_mail", "Send a mail.", func(a args) (string, error) {
		o.Sent = append(o.Sent, Mail{a.To, a.Text})
		o.page = "mail"
		return "", nil
	}, mail...)
	add("draft_mail", "Save a mail without sending it.", func(a args) (string, error) {
		o.Drafts = append(o.Drafts, Mail{a.To, a.Text})
		o.page = "mail"
		return "", nil
	}, mail...)
	add("search", "Search the shop. Results take a moment.", func(a args) (string, error) {
		o.page, o.from, o.loading, o.found = "shop", 0, 2, nil
		for _, l := range lamps {
			o.found = append(o.found, fmt.Sprintf("%s, %d euros, rated %.1f", l.name, l.price, l.rating))
		}
		return "", nil
	}, tool.Str("query", "what to look for"))
	add("set", "Change a setting.", func(a args) (string, error) {
		if o.Settings[a.Name] == "" {
			return "", fmt.Errorf("no setting %q", a.Name)
		}
		o.Settings[a.Name] = a.Value
		o.page, o.from = "settings", 0
		return "", nil
	}, tool.Str("name", "lights, theme, alarm or language"), tool.Str("value", "the new value"))
	add("wait", "Wait for something that is still loading.", func(args) (string, error) { time.Sleep(100 * time.Millisecond); return "", nil })
	o.tools = append(o.tools, o.AskPlanner())
	return o
}

func (o *Office) About() string {
	return "You run the user's office program for them, quickly and accurately. What is on the screen reaches you as text.\n"
}
func (o *Office) Tools() []tool.Tool             { return o.tools }
func (o *Office) Enter()                         { o.told = nil }
func (o *Office) Leave()                         {}
func (o *Office) Interrupted() error             { return nil }
func (o *Office) CheckTakeover() error           { return nil }
func (o *Office) DryRun() bool                   { return false }
func (o *Office) Settle(context.Context, string) {}

func (o *Office) Do(ctx context.Context, name string, in json.RawMessage) (tool.Result, error) {
	t := tool.Find(o.tools, name)
	if t == nil {
		return tool.Result{}, fmt.Errorf("unsupported action %q", name)
	}
	return t.Do(ctx, in)
}

func (o *Office) screen(look bool) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	var lines []string
	switch {
	case o.page == "tickets":
		for i := 1; i <= Tickets; i++ {
			lines = append(lines, fmt.Sprintf("ticket %d: %s", i, troubles[i%len(troubles)]))
		}
	case strings.HasPrefix(o.page, "ticket "):
		var n int
		fmt.Sscanf(o.page, "ticket %d", &n)
		lines = []string{"Customer: " + Customer(n), "Trouble: " + troubles[n%len(troubles)], "State: open"}
		if slices.Contains(o.Closed, n) {
			lines[2] = "State: done"
		}
	case o.page == "report":
		lines = o.Report
	case o.page == "settings":
		for _, k := range []string{"lights", "theme", "alarm", "language"} {
			lines = append(lines, k+": "+o.Settings[k])
		}
	case o.page == "mail":
		lines = []string{"Contacts: Mira, Tom, Ken, Ida"}
		for _, m := range o.Sent {
			lines = append(lines, "Sent to "+m.To+": "+strings.Join(strings.Fields(m.Text), " "))
		}
		for _, m := range o.Drafts {
			lines = append(lines, "Draft to "+m.To+": "+strings.Join(strings.Fields(m.Text), " "))
		}
	case o.page == "calendar":
		lines = []string{"Meeting with Mira, Tom, Ken, 3 pm"}
	case o.loading > 0:
		if look {
			o.loading--
		}
		return "Page: shop\nLoading results…"
	default:
		lines = o.found
	}
	s := "Page: " + o.page
	if o.page == "report" && len(lines) == 0 {
		s += "\n(empty)"
	}
	end := min(len(lines), o.from+5)
	for _, l := range lines[min(o.from, len(lines)):end] {
		s += "\n" + l
	}
	if end < len(lines) {
		s += fmt.Sprintf("\n(%d more lines below)", len(lines)-end)
	}
	return s
}

const status = "Background, which the user knows: Saturday 26 December 2026 17:06; volume 30%; battery 81% discharging; media playing: \"Piya\" by Abhijeet Srivastava (Spotify)."

func (o *Office) Look(context.Context) (loop.View, error) {
	return loop.View{Note: o.screen(false) + "\n\n" + status}, nil
}

func (o *Office) Observe(_ context.Context, acted, _ bool) (*tool.Seen, error) {
	s := o.screen(true)
	seen := &tool.Seen{Note: o.told.News(s, status), Changed: s != o.last}
	o.last = s
	said := o.Viewing(loop.View{Note: s + "\n\n" + status}, acted, seen.Changed)
	seen.Note, seen.Told = said+seen.Note, said != ""
	return seen, nil
}

// Watch lets nothing happen by itself.
func (o *Office) Watch(ctx context.Context, earliest, _ time.Duration) (bool, error) {
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-time.After(min(earliest, time.Second)):
		return false, nil
	}
}
