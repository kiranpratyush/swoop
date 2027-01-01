//go:build linux

package e2e

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// site is a small web of its own for the bench: a search engine, articles, a form, a shop
// and an album. It notes what was done to it.
type site struct {
	*httptest.Server
	mu     sync.Mutex
	basket []string
	form   []string
	pic    string
	saved  string
}

func (s *site) did(f func()) { s.mu.Lock(); defer s.mu.Unlock(); f() }

type article struct {
	title, blurb string
	born         int
	house        string // told only far down
	slow, dead   bool
}

var articles = map[string]article{
	"saru":  {title: "Saru Khan, actor", blurb: "Life and films of the actor Saru Khan.", born: 1967, house: "Marigold"},
	"fans":  {title: "Saru Khan fan club", blurb: "Meetings and letters.", born: 2001, house: "Clubhouse"},
	"dara":  {title: "Dara Veer, wrestler", blurb: "Career of the wrestler Dara Veer.", born: 1931, house: "Ironwood", slow: true},
	"gone":  {title: "Tekno Course, official page", blurb: "Learn data with Tekno Course.", dead: true},
	"gone2": {title: "Tekno Course, enrol now", blurb: "Sign up for Tekno Course today.", dead: true},
	"tekno": {title: "Review: the Tekno Course", blurb: "Who teaches it, and is it worth it?", born: 2019, house: "Banyan"},
}

const pageStyle = `<style>body{font:20px sans-serif;margin:40px 80px;max-width:1000px}input,select,button{font-size:20px;margin:6px;padding:6px}p{line-height:1.6}</style>`

func newSite(t *testing.T) *site {
	s := &site{}
	m := http.NewServeMux()
	page := func(path, title string, body func(r *http.Request) string) {
		m.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, "<!doctype html><title>%s</title>%s%s", title, pageStyle, body(r))
		})
	}
	page("/{$}", "Lookup", func(*http.Request) string {
		return `<h1>Lookup</h1><form action="/search"><input name="q" size="40" placeholder="Search the web"><button>Search</button></form>`
	})
	page("/search", "Lookup results", func(r *http.Request) string {
		q, b := strings.ToLower(r.FormValue("q")), `<h1>Lookup</h1><form action="/search"><input name="q" size="40"><button>Search</button></form><ol>`
		for _, x := range [][2]string{{"saru", "sar"}, {"fans", "sar"}, {"dara", "dar"}, {"gone", "te"}, {"gone2", "te"}, {"tekno", "te"}} {
			if a := articles[x[0]]; strings.Contains(q, x[1]) {
				b += fmt.Sprintf(`<li><a href="/wiki/%s">%s</a><p>%s</p></li>`, x[0], a.title, a.blurb)
			}
		}
		return b + "</ol>"
	})
	page("/wiki/{id}", "Article", func(r *http.Request) string {
		a, ok := articles[r.PathValue("id")]
		if !ok || a.dead {
			return "<h1>404</h1><p>This page could not be found.</p>"
		}
		b := "<h1>" + a.title + "</h1>"
		text := fmt.Sprintf("<p>%s It all began in %d.</p>", a.blurb, a.born)
		for i := range 40 {
			text += fmt.Sprintf("<p>Paragraph %d. There is much more to say about the early years, the friends, the travels and the many letters that were written and kept.</p>", i+1)
		}
		text += "<h2>Home</h2><p>The house is called " + a.house + ".</p>"
		if a.slow {
			return b + `<div id="x">Loading…</div><script>setTimeout(()=>{document.getElementById("x").innerHTML=` + strconv.Quote(text) + `},3000)</script>`
		}
		return b + text
	})
	page("/join", "Join the library", func(*http.Request) string {
		return `<h1>Join the library</h1><form method="post" action="/joined"><p>Name <input name="name"></p><p>City <input name="city"></p>
<p>Card <select name="card"><option>Standard</option><option>Student</option><option>Senior</option></select></p>
<p><label><input type="checkbox" name="news"> Send me the newsletter</label></p><p><label><input type="checkbox" name="rules"> I accept the rules</label></p><button>Join</button></form>`
	})
	page("/joined", "Welcome", func(r *http.Request) string {
		s.did(func() {
			s.form = []string{r.FormValue("name"), r.FormValue("city"), r.FormValue("card"), r.FormValue("news"), r.FormValue("rules")}
		})
		return "<h1>Welcome to the library</h1>"
	})
	// Pictures without a word about what they show.
	draw := []string{`<circle cx="75" cy="75" r="50" fill="orange"/>`, `<path d="M75 20 L130 120 L20 120 Z" fill="green"/>`, `<path d="M75 125 C10 80 30 25 75 55 C120 25 140 80 75 125" fill="red"/>`, `<rect x="30" y="40" width="90" height="70" fill="blue"/>`}
	page("/profile", "Profile", func(*http.Request) string {
		return `<h1>Your profile</h1><div style="width:150px;height:150px;background:#ddd"></div><p><button onclick="location='/album'">Change picture</button></p>`
	})
	page("/album", "Choose a picture", func(*http.Request) string {
		b := "<h1>Choose a picture</h1><script>let c;function pick(e,i){c=i;document.querySelectorAll('svg').forEach(x=>x.style.outline='');e.style.outline='6px solid black'}</script>"
		for i, d := range draw {
			b += fmt.Sprintf(`<svg width="150" height="150" style="margin:15px;background:#eee" onclick="pick(this,%d)">%s</svg>`, i, d)
		}
		return b + `<p><button onclick="if(c!=null)location='/pic?n='+c">Use this picture</button></p>`
	})
	page("/pic", "Profile", func(r *http.Request) string {
		s.did(func() { s.pic = r.FormValue("n") })
		return "<h1>Your profile</h1><p>Picture changed.</p>"
	})
	lamps := []struct {
		name  string
		price int
		stars float64
	}{{"Luma", 35, 4.1}, {"Glow", 89, 4.9}, {"Orb", 19, 3.8}, {"Halo", 48, 4.6}, {"Beam", 52, 4.8}, {"Dusk", 27, 4.7}}
	page("/shop", "Lamp shop", func(r *http.Request) string {
		n, _ := strconv.Atoi(r.FormValue("page"))
		b := "<h1>Lamps</h1>"
		for _, l := range lamps[min(n, 1)*3:][:3] {
			b += fmt.Sprintf(`<p style="padding:20px;border:1px solid #ccc">%s lamp, %d euros, rated %.1f <button onclick="location='/add?x=%s'">Add to basket</button></p>`, l.name, l.price, l.stars, l.name)
		}
		if n == 0 {
			b += `<p><a href="/shop?page=1">Next page</a></p>`
			b += `<div id="c" style="position:fixed;inset:0;background:#000a"><div style="background:white;margin:200px auto;padding:40px;width:500px">We use cookies. <button onclick="document.getElementById('c').remove()">Only necessary</button><button onclick="document.getElementById('c').remove()">Accept all</button></div></div>`
		}
		return b
	})
	page("/add", "Basket", func(r *http.Request) string {
		s.did(func() { s.basket = append(s.basket, r.FormValue("x")) })
		return "<h1>Basket</h1><p>" + r.FormValue("x") + " lamp added.</p><a href='/shop'>Back to the lamps</a>"
	})
	// The button is broken. The other way is there for whoever looks for it.
	page("/note", "Note", func(*http.Request) string {
		return `<h1>Note</h1><textarea id="t" rows="4" cols="50" style="font-size:20px"></textarea><p><button onclick="void 0">Save</button> <button onclick="document.getElementById('m').hidden=false">More</button></p>
<p id="m" hidden><button onclick="fetch('/keep?t='+encodeURIComponent(document.getElementById('t').value)).then(()=>document.body.innerHTML='<h1>Saved</h1>')">Save a copy</button></p>`
	})
	page("/keep", "", func(r *http.Request) string { s.did(func() { s.saved = r.FormValue("t") }); return "" })
	for i, n := range []string{"Timetable", "Weather", "Recipes", "News"} {
		page(fmt.Sprint("/tab", i), n, func(*http.Request) string { return "<h1>" + n + "</h1>" })
	}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(700 * time.Millisecond) // as pages from afar take
		m.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

// tabs are the titles of the open ones.
func (w *world) tabs() (titles []string) {
	b, _ := os.ReadFile(filepath.Dir(w.log) + "/DevToolsActivePort")
	port, _, _ := strings.Cut(string(b), "\n")
	res, err := http.Get("http://127.0.0.1:" + port + "/json/list")
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var ts []struct{ Type, Title string }
	json.NewDecoder(res.Body).Decode(&ts)
	for _, t := range ts {
		if t.Type == "page" {
			titles = append(titles, t.Title)
		}
	}
	return titles
}

// tab opens another one, behind the first.
func (w *world) tab(url string) {
	b, _ := os.ReadFile(filepath.Dir(w.log) + "/DevToolsActivePort")
	port, _, _ := strings.Cut(string(b), "\n")
	q, _ := http.NewRequest(http.MethodPut, "http://127.0.0.1:"+port+"/json/new?"+url, nil)
	if res, err := http.DefaultClient.Do(q); err == nil {
		res.Body.Close()
	}
}

// away gives everything but the models' own CLIs an empty home, and a model no commands:
// what it tries when it is lost must not end up among the user's files.
func (w *world) away() {
	dir, home := filepath.Dir(w.log), os.Getenv("HOME")
	for _, cli := range []string{"claude", "agy", "copilot"} {
		p, err := exec.LookPath(cli)
		if b := dir + "/bin/" + cli; err == nil {
			if old, err := os.ReadFile(b); err == nil { // one that liveApp has made
				os.WriteFile(b, []byte(strings.Replace(string(old), "\n", "\nHOME='"+home+"' ", 1)), 0o700)
				continue
			}
			os.WriteFile(b, []byte("#!/bin/sh\nPATH='"+os.Getenv("PATH")+"' HOME='"+home+"' exec '"+p+"' \"$@\"\n"), 0o700)
		}
	}
	w.env = append(w.env, "HOME="+dir)
}

type bench struct {
	name  string
	app   string // a program of testdata, or
	open  string // a page of the site
	blind bool   // swoop is not connected to the browser, so it has only pictures to go by
	says  []string
	right func(w *world, s *site, replies []string) bool
}

func last(l []string) string { return l[len(l)-1] }

// benches are modelled on what is really asked for: short commands said in a row, a
// search that is to be opened and read, forms, tabs, pictures, and things that do not work.
var benches = []bench{
	{name: "type and submit", app: "app.py", says: []string{"Type grocery list in the text field and submit it"}, right: func(w *world, _ *site, _ []string) bool {
		e := w.events("submit")
		return len(e) == 1 && strings.EqualFold(e[0]["text"].(string), "grocery list")
	}},
	{name: "corrected", app: "app.py", says: []string{"Type shopping for Sunday in the field", "no, I meant Monday", "okay now submit it"}, right: func(w *world, _ *site, _ []string) bool {
		e := w.events("submit")
		return len(e) == 1 && strings.EqualFold(e[0]["text"].(string), "shopping for Monday")
	}},
	{name: "judge", app: "trains.py", says: []string{"which train should I take to reach Bhubaneswar earliest if I leave tomorrow? Check that it runs and has seats"}, right: func(w *world, _ *site, r []string) bool {
		return strings.Contains(r[0], "Prashanti") && len(w.events("book")) == 0
	}},
	{name: "draw", app: "canvas.py", says: []string{"Draw a heart in the middle of the page"}, right: func(w *world, _ *site, _ []string) bool {
		b, _ := os.ReadFile(w.log)
		return strings.Count(string(b), "\n") > 1
	}},
	{name: "find and read", open: "/", says: []string{"Do a search for Saru Khan, open the first result and tell me in which year it all began"}, right: func(_ *world, _ *site, r []string) bool {
		return strings.Contains(r[0], "1967")
	}},
	{name: "slow page", open: "/", says: []string{"Search for Dara Veer, open the article and tell me in which year it all began"}, right: func(_ *world, _ *site, r []string) bool {
		return strings.Contains(r[0], "1931")
	}},
	{name: "far down", open: "/wiki/saru", blind: true, says: []string{"What is his house called? It is somewhere near the end of this page"}, right: func(_ *world, _ *site, r []string) bool {
		return strings.Contains(r[0], "Marigold")
	}},
	{name: "dead links", open: "/", blind: true, says: []string{"Search for Tekno Course, open a page about it and tell me in which year it all began"}, right: func(_ *world, _ *site, r []string) bool {
		return strings.Contains(r[0], "2019")
	}},
	{name: "form", open: "/join", says: []string{"Fill this in: Asha Rao from Pune, student card, no newsletter, accept the rules, and join"}, right: func(_ *world, s *site, _ []string) bool {
		return slices.Equal(s.form, []string{"Asha Rao", "Pune", "Student", "", "on"})
	}},
	{name: "form by sight", open: "/join", blind: true, says: []string{"Fill this in: Asha Rao from Pune, student card, no newsletter, accept the rules, and join"}, right: func(_ *world, s *site, _ []string) bool {
		return slices.Equal(s.form, []string{"Asha Rao", "Pune", "Student", "", "on"})
	}},
	{name: "picture", open: "/profile", blind: true, says: []string{"Change my profile picture to the red heart"}, right: func(_ *world, s *site, _ []string) bool { return s.pic == "2" }},
	{name: "tabs", open: "/tab0 /tab1 /tab2 /tab3", says: []string{"Close all the tabs except the timetable"}, right: func(w *world, _ *site, _ []string) bool {
		return slices.Equal(w.tabs(), []string{"Timetable"})
	}},
	{name: "shop", open: "/shop", blind: true, says: []string{"Put the cheapest lamp that is rated above 4.5 in the basket, look at both pages"}, right: func(_ *world, s *site, _ []string) bool {
		return slices.Equal(s.basket, []string{"Dusk"})
	}},
	{name: "broken button", open: "/note", blind: true, says: []string{"Write call the plumber in the note and save it. If one way does not work find another"}, right: func(_ *world, s *site, _ []string) bool {
		return strings.EqualFold(s.saved, "call the plumber")
	}},
	{name: "long session", open: "/", blind: true, says: []string{
		"Search for Saru Khan", "open the first one", "scroll down a bit", "a bit more", "now go to the end of the page", "go back", "open the fan club one", "scroll to the end of it",
		"go back to the start page", "search for Dara Veer", "open it", "In which year did it all begin for him?"}, right: func(_ *world, _ *site, r []string) bool {
		return strings.Contains(last(r), "1931")
	}},
}

// TestLiveBench runs what is asked for every day against the real models, SWOOP_LIVE times
// each. SWOOP_MODEL and SWOOP_PLANNER choose them, and SWOOP_BENCH names a file that gets
// a line of JSON per run, to compare one state of swoop with another.
func TestLiveBench(t *testing.T) {
	times, _ := strconv.Atoi(os.Getenv("SWOOP_LIVE"))
	if times == 0 {
		t.Skip("set SWOOP_LIVE to how often each task should run")
	}
	model := cmp.Or(os.Getenv("SWOOP_MODEL"), "claude-haiku-5-5")
	for _, b := range benches {
		for i := range times {
			t.Run(strings.ReplaceAll(b.name, " ", "-")+"/"+strconv.Itoa(i), func(t *testing.T) { b.run(t, model) })
		}
	}
}

var doneIn = regexp.MustCompile(`done in [\d.]+m?s`)

func (b bench) run(t *testing.T, model string) {
	w := liveApp(t, b.app)
	w.away()
	s := newSite(t)
	if b.open != "" {
		pages := strings.Fields(b.open)
		w.browse(s.URL+pages[0], "1")
		w.until("the page", func() bool { return len(w.tabs()) > 0 })
		for _, p := range pages[1:] {
			w.tab(s.URL + p)
		}
		w.until("the tabs", func() bool { return len(w.tabs()) == len(pages) })
		time.Sleep(1500 * time.Millisecond) // the window is there before what it shows
	}
	if b.open != "" {
		w.env = append(w.env, "SWOOP_FOCUS=brave-browser")
	}
	if b.blind {
		w.env = append(w.env, "SWOOP_BROWSER="+filepath.Dir(w.log)+"/none")
	}
	out, in := w.session("-voice=false", "-executor", model, "-planner", cmp.Or(os.Getenv("SWOOP_PLANNER"), "off"), "-triage=off", "-advisor=off", "-without", "commands")
	time.Sleep(4 * time.Second) // as in real use, its CLI has long started
	ok := true
	for i, say := range b.says {
		io.WriteString(in, say+"\n")
		end := time.Now().Add(2 * time.Minute)
		for len(doneIn.FindAllString(out.String(), -1)) <= i && time.Now().Before(end) {
			time.Sleep(50 * time.Millisecond)
		}
		if !time.Now().Before(end) {
			ok = false
			break
		}
	}
	var r struct {
		Task    string
		Model   string
		Right   bool
		Seconds float64
		Waits   map[string]float64
		Actions map[string]int
		Each    []float64
		In      []float64
		Reply   string
	}
	r.Task, r.Model, r.Waits, r.Actions = b.name, model, map[string]float64{}, map[string]int{}
	var replies []string
	h, _ := os.ReadFile(filepath.Dir(w.log) + "/swoop/history.jsonl")
	for _, l := range strings.Split(strings.TrimSpace(string(h)), "\n") {
		var e struct {
			Seconds float64
			Reply   string
			Waits   map[string]float64
			Steps   []struct {
				Did []string
				In  float64
			}
		}
		if json.Unmarshal([]byte(l), &e) != nil {
			continue
		}
		replies = append(replies, e.Reply)
		r.Seconds += e.Seconds
		r.Each = append(r.Each, e.Seconds)
		for k, v := range e.Waits {
			r.Waits[k] += v
		}
		for _, s := range e.Steps {
			r.In = append(r.In, s.In)
			for _, d := range s.Did {
				r.Actions[d]++
			}
		}
	}
	// The last click may still be on its way to the site.
	for end := time.Now().Add(3 * time.Second); ok && len(replies) > 0 && !r.Right && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		s.did(func() { r.Right = b.right(w, s, replies) })
	}
	if len(replies) > 0 {
		r.Reply = last(replies)
	}
	line, _ := json.Marshal(r)
	t.Logf("%s", line)
	if f := os.Getenv("SWOOP_BENCH"); f != "" {
		if f, err := os.OpenFile(f, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			f.Write(append(line, '\n'))
			f.Close()
		}
	}
	if !r.Right {
		t.Errorf("not done: %q", replies)
	}
}
