// Command swoop is a low-latency computer-use model. It joins the layers: a platform, the
// desktop made of it, the models that work there, and the loop that keeps them at it.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"swoop/internal/agents"
	"swoop/internal/apps"
	"swoop/internal/apps/browser"
	"swoop/internal/apps/code"
	"swoop/internal/desktop"
	"swoop/internal/grammar"
	"swoop/internal/handover"
	"swoop/internal/keys"
	"swoop/internal/loop"
	"swoop/internal/model"
	"swoop/internal/platform"
	"swoop/internal/platform/host"
	"swoop/internal/plugin"
	"swoop/internal/plugins"
	"swoop/internal/proc"
	"swoop/internal/screen"
	"swoop/internal/servers"
	"swoop/internal/speech"
	"swoop/internal/tool"
	"swoop/internal/ui"
	"swoop/internal/voice"
)

const usage = `swoop: a low-latency computer-use agent

  swoop [flags]            listen and do what you say (you can type too)
  swoop [flags] "task"     run one task and exit
  swoop setup              find your agents, fetch the speech models, set up VS Code
                           and the microphone (swoop setup voice or vscode for one part)
  swoop type               open the line to type in, on the panel
  swoop mute               turn its microphone off or on
  swoop halt               end what a running swoop is doing
  swoop trust              let it do everything without asking you, or ask again
  swoop stop               the same, and end swoop itself if it does nothing
  swoop mics [NAME]        show microphones and levels, or choose one
  swoop usage              what your requests cost, and how much of your plan is used
  swoop voice              list the recordings made with -record, and where they are
  swoop config             show the settings file, creating it if needed
  swoop bench              measure capture, encode and input on this machine
  swoop shot FILE.jpg      save exactly what the model would see

Speak or type while it works to redirect it. Say "stop", move the mouse, or press
Ctrl+C to halt it.

Flags:
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "swoop:", err)
		os.Exit(1)
	}
}

func run() error {
	via := flag.String("via", "auto", "model access: claude (your signed-in Claude Code CLI), api (API key), or auto")
	executor := flag.String("executor", "claude-haiku-5-5", "model that acts; speed matters most here")
	brain := flag.String("planner", "claude-sonnet-5-6", "stronger model that plans and checks alongside; off for none")
	expert := flag.String("advisor", "claude-opus-5-6", "strongest model, asked only when the others are stuck; off for none")
	triage := flag.String("triage", "claude-haiku-5-5", "cheap model that decides whether the planner is needed; off to always ask the planner")
	keep := flag.Bool("history", true, "remember requests and replies on this machine, so the planner learns what you usually mean")
	effort := flag.String("effort", "", "thinking effort of the acting model (low, medium, ...); empty is none or low, whichever is the least it is known to take")
	speech := flag.Bool("voice", true, "listen to the microphone; -voice=false for typing only")
	speak := flag.Bool("speak", false, "also say replies aloud")
	panel := flag.Bool("panel", true, "show a panel at the side of the screen, and a pointer of its own")
	source := flag.String("mic", "", "microphone to use: any part of its name, see swoop mics")
	record := flag.Bool("record", false, "keep recordings of what you say on this machine, to improve recognition; see swoop voice")
	hear := flag.Bool("hear", false, "let the model listen to what you say, not only read it: sends the recordings to it; only Gemini, through agy, can listen")
	mute := flag.Bool("mute", false, "start with the microphone muted; toggle with swoop mute")
	trust := flag.Bool("trust", false, "never ask before running commands or typing into terminals; toggle with swoop trust")
	room := flag.Int64("context", 0, "tokens after which the conversation starts afresh with a summary (0: the default)")
	pause := flag.Duration("pause", 400*time.Millisecond, "silence that ends a command")
	patience := flag.Duration("patience", 800*time.Millisecond, "silence that ends any other sentence; more if you are cut off while thinking, less for quicker answers")
	without := flag.String("without", "", "plugins to leave out, such as draw,handover; have draw, code, browser, commands, handover and the servers in mcp.json")
	shortcuts := map[string]*string{
		proc.Type: flag.String("key-type", "ctrl+alt+enter", "shortcut that opens the line to type in, from anywhere; off for none"),
		proc.Mute: flag.String("key-mute", "ctrl+alt+m", "shortcut that turns the microphone off and on; off for none"),
		proc.Halt: flag.String("key-stop", "ctrl+alt+backspace", "shortcut that ends what swoop is doing; off for none"),
	}
	output := flag.String("output", "", "output to control, e.g. DP-3; default is the focused one")
	size := flag.Int("size", 1280, "long edge of screenshots in pixels")
	quality := flag.Int("quality", 75, "JPEG quality")
	turns := flag.Int("max-turns", 40, "check in after this many model turns without a reply")
	longest := flag.Duration("max-job", 2*time.Hour, "stop jobs that go on, such as watching for something, after this long")
	trace := flag.String("trace", "", "append per-turn timings to this JSONL file")
	beside := flag.String("cowork", askFirst, "with two screens, let swoop work on one while you use the other: a screen's name, ask, or off")
	dry := flag.Bool("dry-run", false, "print actions without performing them")
	takeover := flag.Bool("takeover", true, "stop when you move the mouse")
	flag.Func("agent", "NAME=PATH of an agent that swoop may use, such as copilot=/usr/bin/copilot; can be given more than once", agents.Set)
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage); flag.PrintDefaults() }
	if err := loadConfig(configPath(), flag.CommandLine); err != nil {
		return err
	}
	flag.Parse()

	dcfg := desktop.Config{Output: *output, MaxLong: *size, Quality: *quality, Takeover: *takeover, DryRun: *dry}
	switch flag.Arg(0) {
	case "setup":
		return prepare(flag.Arg(1))
	case "stop":
		return proc.Tell(proc.Stop)
	case "mute":
		return proc.Tell(proc.Mute)
	case "type":
		return proc.Tell(proc.Type)
	case "halt":
		return proc.Tell(proc.Halt)
	case "trust":
		return proc.Tell(proc.Trust)
	case "mics":
		return mics(flag.Arg(1))
	case "voice":
		return openClips().report(os.Stdout)
	case "usage":
		err := usageReport(os.Stdout, openHistory().recent(1<<30), time.Now())
		shown := map[string]bool{}
		for _, m := range []string{*executor, *brain, *triage, *expert} {
			if name, c := model.Usage(m); c != nil && !shown[name] {
				shown[name] = true
				fmt.Printf("\nLeft of the plan that %s uses:\n", name)
				c.Stdout, c.Stderr = os.Stdout, os.Stderr
				c.Run()
			}
		}
		return err
	case "config":
		return showConfig(os.Stdout, configPath())
	case "bench":
		return bench(dcfg)
	case "shot":
		return shot(dcfg, flag.Arg(1))
	}
	task := strings.Join(flag.Args(), " ")
	if _, err := os.Stat(voice.ModelDir()); err != nil && task == "" && *speech && terminal(os.Stdin) {
		return onboard() // the very first start; the settings it writes are read by the next
	}

	editor, web := code.New(), browser.New()
	added, err := servers.Load(servers.Path())
	if err != nil {
		return err
	}
	with, err := plugins.All(editor, web, added, *without)
	if err != nil {
		return err
	}
	for _, s := range added {
		defer s.Close()
	}
	var others *handover.Plugin // nil if it was left out
	for _, p := range with {
		if h, ok := p.(*handover.Plugin); ok {
			others = h
			defer h.Close()
		}
	}
	uses := func(name string) bool {
		return slices.ContainsFunc(with, func(p plugin.Plugin) bool { return p.Name() == name })
	}
	defer editor.Close()
	defer web.Close()
	sys, err := host.Open()
	if err != nil {
		return err
	}
	defer sys.Close()
	desk, err := desktop.Open(dcfg, sys, with...)
	if err != nil {
		return err
	}
	defer desk.Close()
	if *output == "" && (task == "" || *beside != askFirst) {
		if err := share(desk, *beside, os.Stdin, os.Stderr); err != nil {
			return err
		}
	}
	acfg := model.Config{Context: *room, Model: *executor, MaxTurns: *turns, Effort: *effort, Log: os.Stderr}
	if *trace != "" {
		f, err := os.OpenFile(*trace, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		acfg.Trace = f
	}
	acfg.Asking = desk.Gate.Open
	useVoice := *speech && task == ""
	if useVoice {
		acfg.Extra += voiceHint
	}
	var past *history
	if *keep && !*dry {
		past = openHistory()
	}
	var busy func(string) // the panel, once there is one
	acfg.Busy = func(what string) {
		if busy != nil {
			busy(what)
		}
	}
	hands, name, err := open(*via, acfg, desk, *brain, *triage, *expert, past)
	if err != nil {
		return err
	}
	backend := &loop.Long{Hands: hands, World: desk, Log: os.Stderr, Max: *longest, Spent: model.UsedUp,
		Taken: func(err error) bool { return errors.Is(err, desktop.ErrTakeover) }}
	defer backend.Close()
	go backend.Warm(context.Background())
	held := func() time.Duration { return 0 }
	if p, ok := hands.(*loop.Pair); ok {
		held = p.Held
	}
	s := &session{held: held, backend: backend, desk: desk, editor: editor, past: past, habits: openHabits(past), partial: make(chan string, 1), in: make(chan event, 16), stop: make(chan struct{}, 4), mute: make(chan struct{}, 1), results: make(chan handover.Job, 16), permits: make(chan *permission, 16), settled: make(chan error, 1), others: others}
	if others != nil {
		others.Permit = func(ctx context.Context, r tool.Request) error { return s.allow(ctx, desk.Gate.Ask, r) }
		if task == "" { // for a single task swoop has to wait for the result
			others.Done = func(j handover.Job) { s.results <- j }
			others.Asked = others.Done
			others.Permit = s.permit
		}
	}
	if !uses(editor.Name()) {
		s.editor = nil
	}
	hush, err := proc.Listen(s.told)
	if err != nil {
		return err
	}
	defer hush()
	desk.Gate.Show = s.ask
	if *keep && !*dry {
		desk.Gate.Note = keepDecision
	}
	if *panel {
		if scr, err := sys.Panel(); err == nil { // elsewhere the terminal has to do
			s.ui = ui.New(scr, desk.OutputName())
			defer s.ui.Close()
			desk.OnAction, desk.OnPoint, desk.Low = s.ui.Doing, s.ui.Point, s.ui.Low
			backend.Tell, busy = s.ui.Doing, s.ui.Doing
			if p, ok := hands.(*loop.Pair); ok {
				p.Draft = s.ui.Doing
			}
			web.Ask = s.ui.Doing
			if s.others != nil {
				go s.follow()
			}
			s.ui.Typable(func(line string) {
				fmt.Fprintf(os.Stderr, "\r\033[K> %s  (typed)\n", line)
				s.in <- typed(line)
			})
			desk.Wait = s.ui.Typed
			s.ui.Stoppable(func() { s.told(proc.Halt) })
			s.ui.Answered(func(yes bool) { desk.Gate.Answer(yes) })
		}
	}
	if *trust {
		s.trust(true)
	}
	if task == "" {
		release, err := s.bind(sys, shortcuts)
		if err != nil {
			return err
		}
		defer release()
	}
	go func() {
		if !uses(web.Name()) {
			return
		}
		web.Warm()
		if !web.Offered() {
			fmt.Fprintf(os.Stderr, "\r\033[KWeb pages go by sight, which is slow. To let swoop read them, open %s in your browser and switch it on.\n", browser.Switch)
		}
	}()
	s.dry, s.hear, s.model = *dry, *hear, *executor
	if *hear && !model.Listens(*executor) {
		fmt.Fprintf(os.Stderr, "%s cannot listen, so it gets your words as text only. For hear = true, use a Gemini model.\n", *executor)
	}
	w, h := desk.Size()
	who := *executor
	if *brain != "off" && *brain != "" {
		who += " with " + *brain + " planning"
	}
	fmt.Fprintf(os.Stderr, "swoop: %s at %dx%d, %s, via %s\n", desk.OutputName(), w, h, who, name)
	if task != "" {
		go readLines(os.Stdin, s.in)
		return s.work(event{text: task})
	}
	if *record {
		s.clips = openClips()
	}
	if useVoice {
		if err := s.listen(*source, *pause, *patience, *mute, *speak); err != nil {
			if s.ui == nil {
				return fmt.Errorf("%w (or use -voice=false)", err)
			}
			s.lis, s.deaf = nil, true // there is still the keyboard
			fmt.Fprintf(os.Stderr, "No voice: %v. Type instead.\n", err)
			s.ui.Deaf("I cannot hear you: " + err.Error() + ". Type instead.")
		} else {
			fmt.Fprintln(os.Stderr, "Listening. Speak or type; say \"stop\" to halt.")
		}
	}
	go readLines(os.Stdin, s.in)
	return s.loop()
}

const voiceHint = `
- The user talks to you; messages are speech transcripts and may contain misheard words. Judge what was meant from the screen. If a message is clearly not addressed to you (background talk, a video), do nothing and reply with just "-".
- Two speech recognisers listen. When they disagree you get both versions: neither is reliable, so work out from the open file, the page and common sense what was said ("mainstream arcs" is "main string args").
- Your replies appear in a small panel: at most 12 words, no markdown.`

func open(via string, cfg model.Config, desk *desktop.Desktop, brain, triage, expert string, past *history) (loop.Hands, string, error) {
	think := brain != "" && brain != "off"
	prompt := loop.PlannerPrompt + past.prompt()
	if via == "auto" {
		via = "claude"
		if _, err := agents.Get("claude"); os.Getenv("ANTHROPIC_API_KEY") != "" || err != nil && os.Getenv("ANTHROPIC_AUTH_TOKEN") != "" {
			via = "api"
		}
	}
	if via != "claude" && via != "api" {
		return nil, "", fmt.Errorf("unknown -via %q", via)
	}
	command, only := model.Program(cfg.Model)
	hands := func() (loop.Hands, error) {
		name, client, elsewhere, err := model.Elsewhere(cfg.Model)
		if err != nil {
			return nil, err
		}
		if !elsewhere {
			if only || via == "claude" {
				return model.NewCLI(cfg, desk)
			}
			client = anthropic.NewClient()
		}
		cfg.Model = name
		return model.New(cfg, client, desk), nil
	}
	mind := func(which, prompt string) (loop.Mind, error) {
		name, client, elsewhere, err := model.Elsewhere(which)
		if err != nil {
			return nil, err
		}
		if !elsewhere {
			if _, only := model.Program(which); only || via == "claude" {
				return model.NewCLIMind(name, "", prompt)
			}
			client = anthropic.NewClient()
		}
		return model.NewAPIMind(name, "", prompt, client), nil
	}
	name := "the " + command + " CLI"
	if !only && via == "api" {
		name = "the API"
	}
	b, err := hands()
	if err != nil {
		return nil, "", err
	}
	if !think {
		return loop.Steady{Hands: b}, name, nil
	}
	m, err := mind(brain, prompt)
	if err != nil {
		b.Close()
		return nil, "", err
	}
	p := loop.NewPair(b, m, desk, cfg.Log)
	if expert != "" && expert != "off" && expert != brain {
		p.Senior = func() (loop.Mind, error) { return mind(expert, prompt) }
	}
	if triage != "" && triage != "off" && triage != brain {
		if p.Triage, err = mind(triage, prompt); err != nil {
			p.Close()
			return nil, "", err
		}
	}
	return p, name, nil
}

// hearPatience is the longest silence to wait for if the model hears the sound itself.
const hearPatience = 500 * time.Millisecond

type event struct {
	text string
	alt  string // what the other recogniser heard
	stop bool
	eof  bool
	hand bool   // typed
	wav  []byte // the sound of it, if the model is to listen
	with string // what goes with it that nobody said, such as a result to work on
}

// session joins everything the user can say or type into one stream of instructions.
type session struct {
	backend *loop.Long
	held    func() time.Duration // how long the planner kept the last reply back
	desk    *desktop.Desktop
	editor  *code.Code
	past    *history // nil with -history=false
	habits  *habits  // likewise
	in      chan event
	dry     bool
	hear    bool   // the model gets the sound too
	model   string // that acts
	stop    chan struct{}
	mute    chan struct{}
	others  *handover.Plugin           // nil if it was left out
	results chan handover.Job          // of work that other agents did, and their questions
	late    []handover.Job             // that came while swoop was at work
	shown   atomic.Pointer[permission] // what an agent asks and the user sees now
	permits chan *permission           // that they want
	settled chan error                 // what became of the one the user is asked for
	open    *permission                // that one; nil if there is none
	later   []*permission              // put off while swoop does something else
	spk     *voice.Speaker             // nil unless -speak
	ui      *ui.UI                     // nil with -panel=false
	second  voice.Second               // nil if it is not installed
	lis     *voice.Listener
	deaf    bool // was to listen, but cannot

	clips     *clips      // nil unless -record
	last      *repeatable // may be nil
	asked     time.Time   // when swoop last asked the user something
	alone     atomic.Bool // nobody types in the terminal any more
	dictating atomic.Bool // everything that is not a command is code
	partial   chan string // the latest unfinished words, for the preview
}

func (s *session) listen(source string, pause, patience time.Duration, muted, speak bool) error {
	type choice struct {
		source, note string
		err          error
	}
	picked := make(chan choice, 1)
	go func() { // alongside loading the models, which takes about as long
		src, note, err := voice.PickMic(source)
		picked <- choice{src, note, err}
	}()
	rec, err := voice.LoadRecognizer(voice.DefaultID)
	if err != nil {
		return err
	}
	if s.second, err = voice.LoadSecond(); err != nil {
		return err
	}
	if s.second == nil {
		fmt.Fprintln(os.Stderr, "Run swoop setup voice to add the second speech model: much better at code.")
	}
	s.lis = &voice.Listener{Rec: rec, EndSilence: pause, Patience: patience, Second: s.second}
	s.lis.Keep = s.clips != nil || s.hear
	if s.hear && model.Listens(s.model) {
		// Whoever goes on after a short pause interrupts a model that has not acted yet.
		s.lis.Hurry, s.lis.Patience = true, min(patience, hearPatience)
	}
	s.lis.Whole = func(said string) bool { return grammar.Whole(said, s.inEditor(s.desk.Focused())) }
	s.lis.Ready = func(said string) bool {
		w := s.desk.Focused()
		editor := s.inEditor(w) // code comes in short pieces, and joins up by itself
		_, known := grammar.Match(said, editor)
		return known || editor || s.local(said, w)
	}
	if speak {
		if s.spk, err = voice.LoadSpeaker(); err != nil {
			return err
		}
		s.lis.Echo = s.spk.Speaking
	}
	s.lis.Muted.Store(muted)
	s.ui.Mute(muted)
	c := <-picked
	if c.err != nil {
		return c.err
	}
	if c.note != "" {
		fmt.Fprintln(os.Stderr, c.note)
	}
	mic, err := voice.OpenMic(c.source)
	if err != nil {
		return err
	}
	go s.preview()
	s.ui.Mutable(func() { s.told(proc.Mute) })
	go func() {
		for range s.mute {
			m := !s.lis.Muted.Load()
			s.lis.Muted.Store(m)
			s.ui.Mute(m)
			fmt.Fprintf(os.Stderr, "\r\033[Kmicrophone %s\n", map[bool]string{true: "muted", false: "on"}[m])
		}
	}()
	go func() {
		defer mic.Close()
		fresh := true
		err := s.lis.Listen(mic, func(e voice.Event) {
			switch e.Kind {
			case voice.Partial:
				if fresh {
					fresh = false
					go s.learn() // what is on show, in time for the second recogniser
				}
				s.ui.Hearing(e.Text)
				select {
				case <-s.partial: // only the newest matters
				default:
				}
				s.partial <- e.Text
				fmt.Fprintf(os.Stderr, "\r\033[K  … %s", e.Text)
			case voice.Stop:
				if s.spk != nil {
					s.spk.Quiet()
				}
				s.in <- event{stop: true}
			case voice.Final:
				fmt.Fprintf(os.Stderr, "\r\033[K> %s  (heard %dms after you stopped)\n", e.Text, e.Lag.Milliseconds())
				fresh = true
				s.clips.add(e.Audio, e.Text, e.Alt)
				said := event{text: e.Text, alt: e.Alt}
				if s.hear {
					said.wav = voice.WAV(e.Audio)
				}
				s.in <- said
			}
		})
		fmt.Fprintln(os.Stderr, "\r\033[Kmicrophone closed", errText(err))
		s.ui.Deaf("The microphone is gone. Type instead, or start swoop again.")
	}()
	return nil
}

// bind makes the shortcuts work, and has the panel show those that do.
func (s *session) bind(sys platform.Platform, wanted map[string]*string) (release func(), err error) {
	var ss []platform.Shortcut
	for _, word := range []string{proc.Type, proc.Mute, proc.Halt} {
		if k := *wanted[word]; k != "" && k != "off" {
			c, err := keys.ParseCombo(k)
			if err != nil {
				return nil, fmt.Errorf("the shortcut for %s: %w", word, err)
			}
			if c.Mods&(keys.Ctrl|keys.Alt|keys.Super) == 0 {
				return nil, fmt.Errorf("the shortcut for %s, %s, needs ctrl, alt or super, or it could not be typed any more", word, k)
			}
			ss = append(ss, platform.Shortcut{Word: word, Keys: c})
		}
	}
	failed, release := sys.Shortcuts(ss, s.told)
	works := map[string]string{}
	for _, x := range ss {
		label := keys.Label(*wanted[x.Word])
		switch err := failed[x.Word]; {
		case err == nil:
			works[x.Word] = label
		case errors.Is(err, platform.ErrUnsupported):
			fmt.Fprintf(os.Stderr, "%s: swoop cannot set shortcuts on this desktop. Have yours run: swoop %s\n", label, x.Word)
		default:
			fmt.Fprintf(os.Stderr, "%s, to %s: %v. Choose another in the settings (swoop config).\n", label, x.Word, err)
		}
	}
	s.ui.Shortcuts(works[proc.Type], works[proc.Mute], works[proc.Halt])
	return release, nil
}

// trust has swoop do everything without asking, or ask again.
func (s *session) trust(on bool) {
	s.desk.Gate.Trust(on)
	s.ui.Trust(on)
	fmt.Fprintf(os.Stderr, "\r\033[K%s\n", map[bool]string{true: "trusted: nothing needs your approval now. swoop trust turns that off", false: "asking for approval again"}[on])
}

// told acts on "swoop stop", "swoop mute" and the like. It must not block.
func (s *session) told(word string) {
	if word == proc.Type {
		s.ui.Type()
		return
	}
	if word == proc.Trust {
		s.trust(!s.desk.Gate.Trusts())
		return
	}
	if word == proc.Halt {
		select {
		case s.in <- event{stop: true}: // nothing happens if there is no work
		default:
		}
		return
	}
	c := s.stop
	if word == proc.Mute {
		c = s.mute
	}
	select {
	case c <- struct{}{}:
	default:
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *session) loop() error {
	remind := time.NewTicker(3 * time.Minute)
	defer remind.Stop()
	for {
		if len(s.late) > 0 {
			j := s.late[0]
			s.late = s.late[1:]
			s.postpone()
			s.handed(j)
			continue
		}
		permits := s.permits
		if s.reopen(); s.open != nil {
			permits = nil // one at a time
		}
		if s.lis == nil {
			fmt.Fprint(os.Stderr, "> ")
		}
		select {
		case <-s.stop:
			fmt.Fprintln(os.Stderr)
			return nil
		case j := <-s.results: // between requests, so that it interrupts nothing
			s.postpone()
			s.handed(j)
		case q := <-permits:
			s.put(q)
		case err := <-s.settled:
			s.settle(err)
		case <-remind.C: // the panel shows a question only for a while
			if open := s.waiting(); len(open) > 0 && s.open == nil {
				s.question(open[0])
			}
		case e := <-s.in:
			if e.eof && s.lis == nil {
				if s.deaf { // started without a terminal, but there is the panel
					continue
				}
				return nil
			}
			if e.stop && s.open != nil {
				s.desk.Gate.Answer(false)
			}
			if e.text == "" || s.answers(e) {
				continue
			}
			s.postpone()
			if s.others != nil {
				e.with = s.others.Open()
			}
			if speech.Filler(e.text, e.with != "" || time.Since(s.asked) < 90*time.Second) {
				s.ui.Idle("", false)
				continue
			}
			if s.cowork(e) || s.quick(e) || s.dictate(e) || s.app(e) || s.visit(e) || s.habit(e) {
				if !s.dictating.Load() {
					s.backend.Aside(e.text)
				}
				continue
			}
			if s.others != nil {
				s.others.Heard(e.text)
			}
			if err := s.work(e); err != nil {
				fmt.Fprintln(os.Stderr, "swoop:", err)
				if errors.Is(err, errStopped) {
					s.ui.Idle("", false)
				} else {
					s.tell(err.Error(), true)
				}
			}
		}
	}
}

// handed takes back what another agent was given to do: it is shown to the user, and swoop
// goes on with it if that was the plan.
func (s *session) handed(j handover.Job) {
	if j.Question != "" {
		if slices.ContainsFunc(s.waiting(), func(o handover.Job) bool { return o.ID == j.ID && o.Question == j.Question }) {
			s.question(j)
		}
		return
	}
	if j.Stopped() {
		return
	}
	sum := s.came(j)
	if j.Err == nil && j.Then != "" {
		err := s.work(event{text: j.Then, with: "(" + j.Agent + " has finished what you handed over for the user. This is what you were to do with the result then. Do not hand it over again.)\n" + j.Handed()})
		if err == nil {
			return
		}
		fmt.Fprintln(os.Stderr, "swoop:", err)
	}
	s.backend.Aside(fmt.Sprintf("job %d of %s ended; handover op result has its answer", j.ID, j.Agent))
	s.tell(sum, j.Err != nil)
}

// came notes the result of a job, and returns the gist of it.
func (s *session) came(j handover.Job) string {
	sum := j.Summary()
	fmt.Fprintf(os.Stderr, "\r\033[K%s\n", j.Result())
	s.past.add(entry{At: time.Now(), Said: "(job " + fmt.Sprint(j.ID) + " for " + j.Agent + ") " + j.Task, Reply: sum, Outcome: "done"})
	return sum
}

// follow keeps the panel current on what other agents are doing.
func (s *session) follow() {
	shown := ""
	for range time.Tick(time.Second) {
		if now := s.others.Now(); now != shown {
			shown = now
			s.ui.Beside(now)
		}
	}
}

// tell shows a reply where the user is looking, not only in the terminal.
func (s *session) tell(text string, failed bool) {
	if s.asked = (time.Time{}); strings.HasSuffix(text, "?") {
		s.asked = time.Now()
	}
	s.ui.Idle(text, failed)
	if s.spk != nil && text != "" {
		s.spk.Say(text)
	}
}

// mics lists microphones with their live level, or saves which one to use.
func mics(choice string) error {
	if choice == "auto" {
		return voice.SaveMic("")
	}
	if choice != "" {
		ms, err := voice.Mics()
		if err != nil {
			return err
		}
		m, err := voice.Find(ms, choice)
		if err != nil {
			return err
		}
		fmt.Printf("swoop will use %q from now on (undo with: swoop mics auto)\n", m.Label)
		return voice.SaveMic(m.Name)
	}
	fmt.Fprintln(os.Stderr, "Say something...")
	ms, err := voice.Probe()
	if err != nil {
		return err
	}
	saved := voice.SavedMic()
	for _, m := range ms {
		level := "silent"
		if !m.Dead() {
			// -70 dB to 0 dB across 20 blocks
			level = strings.Repeat("#", min(20, max(1, int((20*math.Log10(m.Peak)+70)*20/70))))
		}
		mark := " "
		if m.Name == saved {
			mark = "*"
		}
		fmt.Printf("%s %-20s  %s\n", mark, level, m.Label)
	}
	fmt.Println("\nTo choose one: swoop mics PART-OF-NAME")
	return nil
}

// full is what a model is given: both hearings, if they differ.
func (e event) full() string {
	s := e.text
	if e.alt != "" {
		s = fmt.Sprintf("%s\n(The other recogniser heard: %q)", e.text, e.alt)
	}
	if e.with != "" {
		s += "\n" + e.with
	}
	return s
}

// learn passes on the names now on show, so that they are recognised when spoken.
func (s *session) learn() {
	if s.second == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.second.Expect(s.desk.Names(ctx))
}

// preview shows code taking shape in the editor while it is being said.
func (s *session) preview() {
	for text := range s.partial {
		if w := s.desk.Focused(); s.inEditor(w) {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			s.editor.Quick(ctx, w, map[string]any{"op": "preview", "said": text, "force": s.dictating.Load()})
			cancel()
		}
	}
}

// inEditor reports whether w is the editor, and swoop may write into it by itself.
func (s *session) inEditor(w apps.Window) bool {
	return s.editor != nil && strings.Contains(strings.ToLower(w.Class), "code")
}

var (
	startDictation = regexp.MustCompile(`(?i)^(okay |ok |please )?(start|begin|turn on|switch to|enter)? ?(dictation|dictating|code mode|coding mode|dictation mode)( on)?[.!]?$`)
	stopDictation  = regexp.MustCompile(`(?i)^(okay |ok |please )?(stop|end|turn off|exit|leave|finish) (the )?(dictation|dictating|code mode|coding mode|dictation mode)[.!]?$|^command mode[.!]?$`)
	addressed      = regexp.MustCompile(`(?i)^(hey |okay |ok )?(swoop|claude|assistant)\b[,.]? ?`)
)

// dictate writes spoken code through the editor and its language server, without a model.
// It reports false if this does not read as code, and nothing has changed then.
func (s *session) dictate(e event) bool {
	switch {
	case stopDictation.MatchString(e.text):
		s.dictating.Store(false)
		s.ui.Idle("✓ dictation off", false)
		return true
	case startDictation.MatchString(e.text):
		s.dictating.Store(true)
		s.ui.Idle("✓ dictation on: what you say is code. For anything else start with \"Claude\"", false)
		return true
	}
	w := s.desk.Focused()
	if !s.inEditor(w) || s.dry || addressed.MatchString(e.text) {
		return false
	}
	t0 := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	ok, wrote, err := s.editor.Quick(ctx, w, map[string]any{"op": "dictate", "said": []string{e.text, e.alt}, "force": s.dictating.Load()})
	if !ok || err != nil {
		return false
	}
	fmt.Fprintf(os.Stderr, "  wrote %s in %dms\n", wrote, time.Since(t0).Milliseconds())
	s.ui.Idle("✓ "+wrote, false)
	return true
}

// repeatable is a command that "more" does again, as long as the same window has focus.
type repeatable struct {
	cmd    grammar.Command
	window apps.Window
}

// quick carries out a fixed command at once, without a model.
func (s *session) quick(e event) bool {
	w := s.desk.Focused()
	inEditor := s.inEditor(w)
	last := s.last
	s.last = nil
	for _, said := range []string{e.text, e.alt} {
		c, ok := grammar.Match(said, inEditor)
		if !ok && last != nil && grammar.More(said) && last.window == w {
			c, ok = last.cmd, true
		}
		if !ok {
			continue
		}
		t0 := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var err error
		if c.Code != nil {
			var here bool
			if here, _, err = s.editor.Quick(ctx, w, c.Code); !here || err != nil {
				return false // the model can still work it out
			}
		} else {
			raw, _ := json.Marshal(c.Input)
			if s.dry {
				fmt.Fprintf(os.Stderr, "  %s %s (dry run)\n", c.Action, raw)
			} else if err = s.desk.Here(ctx, c.Action, raw); err != nil {
				return false
			}
		}
		if c.Again {
			s.last = &repeatable{c, w}
		}
		fmt.Fprintf(os.Stderr, "  %s: done in %dms\n", c.Say, time.Since(t0).Milliseconds())
		s.ui.Idle("✓ "+c.Say, false)
		return true
	}
	return false
}

// habit repeats what a model did for the same words before.
func (s *session) habit(e event) bool {
	steps := s.habits.find(e.text, s.desk.Focused().Class)
	if len(steps) == 0 || s.dry {
		return false
	}
	t0 := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	s.desk.Heard(e.text)
	defer s.desk.Yield(ctx)
	for _, st := range steps {
		st, ok := s.desk.Resolve(st)
		if !ok {
			return false
		}
		if _, err := s.desk.Do(desktop.Replay(ctx), st.Name, st.Input); err != nil {
			return false // the model takes over from here
		}
	}
	fmt.Fprintf(os.Stderr, "  as before: done in %dms\n", time.Since(t0).Milliseconds())
	s.ui.Idle("✓ "+speech.Clean(e.text), false)
	return true
}

// instant does one thing without a model, and reports whether it worked.
func (s *session) instant(say, action string, raw json.RawMessage) bool {
	if s.dry {
		return false
	}
	t0 := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	defer s.desk.Yield(ctx)
	if _, err := s.desk.Do(desktop.ByUser(ctx), action, raw); err != nil {
		return false
	}
	fmt.Fprintf(os.Stderr, "  %s: done in %dms\n", say, time.Since(t0).Milliseconds())
	s.ui.Idle("✓ "+say, false)
	return true
}

var byName = regexp.MustCompile(`^(open|launch|start|show|show me|focus|focus on|switch to|go to|bring up|expand|maximize|maximise) (?:the |my )?(.+?)(?: (?:app|application|window))?$`)

// local reports whether words can be carried out without a model, as app, visit and habit
// do. It does nothing itself, for it is asked while the user may still be speaking.
func (s *session) local(said string, focus apps.Window) bool {
	if s.dry {
		return false
	}
	clean := speech.Clean(said)
	if _, ok := s.arrangement(clean); ok {
		return true
	}
	if m := byName.FindStringSubmatch(clean); m != nil {
		if window, app := s.desk.Called(m[2]); window != "" || app != "" && !grows(m[1]) {
			return true
		}
	}
	return site(said, "") != "" || s.habits.knows(said, focus.Class)
}

func grows(verb string) bool {
	return strings.HasPrefix(verb, "expand") || strings.HasPrefix(verb, "maximi")
}

// app brings up a program by name at once: its window if it has one, else a new one.
func (s *session) app(e event) bool {
	if s.dry {
		return false
	}
	t0 := time.Now()
	said := speech.Clean(e.text)
	if s.arrange(said) {
		fmt.Fprintf(os.Stderr, "  %s: done in %dms\n", said, time.Since(t0).Milliseconds())
		return true
	}
	m := byName.FindStringSubmatch(said)
	if m == nil {
		return false
	}
	window, app := s.desk.Called(m[2])
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	do := func(action string, in map[string]any) bool {
		in["action"] = action
		raw, _ := json.Marshal(in)
		if action != "launch_app" {
			return s.desk.Here(ctx, action, raw) == nil
		}
		defer s.desk.Yield(ctx)
		_, err := s.desk.Do(ctx, action, raw)
		return err == nil
	}
	grow := grows(m[1])
	switch {
	case window != "":
		if !do("focus_window", map[string]any{"id": window}) || grow && !do("window", map[string]any{"op": "maximize", "id": window}) {
			return false
		}
	case app != "" && !grow:
		if !do("launch_app", map[string]any{"name": app}) {
			return false
		}
	default:
		return false
	}
	fmt.Fprintf(os.Stderr, "  %s %s: done in %dms\n", m[1], m[2], time.Since(t0).Milliseconds())
	s.ui.Idle("✓ "+m[1]+" "+m[2], false)
	return true
}

var (
	dismiss = regexp.MustCompile(`^(close|quit|minimi[sz]e) (?:the |my )?(.+?)(?: (?:app|application|window))?$`)
	carry   = regexp.MustCompile(`^(?:move|send|throw|put|bring|shift) (?:(?:the |my )?(.+?)(?: (?:app|application|window|screen))? )?(?:to|on|onto|in|into) (?:the |my )?(.+?)(?: (?:screen|monitor|display))?$`)
	place   = regexp.MustCompile(`^workspace (\d+)$`)
	it      = map[string]bool{"": true, "it": true, "this": true, "that": true, "window": true, "this window": true, "that window": true}
)

// arrangement is what to do with which window, if the words are about closing, minimising or
// moving one by name, and it is plain which is meant.
func (s *session) arrangement(said string) (map[string]any, bool) {
	in := map[string]any{"action": "window"}
	var name string
	if m := dismiss.FindStringSubmatch(said); m != nil {
		if in["op"] = "minimize"; m[1] == "close" || m[1] == "quit" {
			if in["op"] = "close"; it[m[2]] && m[2] != "window" && m[2] != "this window" && m[2] != "that window" {
				return nil, false // "close it" may well mean a tab or a dialog
			}
		}
		name = m[2]
	} else if m := carry.FindStringSubmatch(said); m != nil {
		in["op"], in["to"], name = "to_monitor", m[2], m[1]
	} else {
		return nil, false
	}
	if it[name] {
		name = ""
	}
	ws := s.desk.Open(name)
	if to, _ := in["to"].(string); to != "" {
		if n := place.FindStringSubmatch(to); n != nil {
			in["op"], in["to"] = "to_workspace", n[1]
		} else {
			// The one that is not there yet must be the one they mean.
			ws = slices.DeleteFunc(ws, func(w platform.Window) bool {
				m, ok := s.desk.Screen(to, w)
				return !ok || m.Name == w.Monitor
			})
		}
	}
	if len(ws) == 0 || len(ws) > 1 && in["op"] == "close" {
		return nil, false
	}
	in["id"] = ws[0].ID
	return in, true
}

// arrange carries that out at once. Otherwise it does nothing and reports false.
func (s *session) arrange(said string) bool {
	in, ok := s.arrangement(said)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, _ := json.Marshal(in)
	if err := s.desk.Here(ctx, "window", raw); err != nil {
		return false // it may be asking something, which the model can look at
	}
	s.ui.Idle("✓ "+said, false)
	return true
}

var errStopped = errors.New("stopped")

// work runs one instruction. Anything said meanwhile redirects it; "stop" ends it.
func (s *session) work(first event) error {
	type outcome struct {
		reply string
		err   error
	}
	home := s.desk.Home()
	focus := s.desk.Focused().Class
	defer home()
	for next := []event{first}; len(next) > 0; {
		var said, full []string
		for _, e := range next {
			said, full = append(said, e.text), append(full, e.full())
		}
		task := strings.Join(full, " ")
		var wav []byte
		if len(next) == 1 { // else one recording would stand for all of it
			wav = next[0].wav
		}
		next = nil
		s.ui.Working(strings.Join(said, " "))
		s.ui.Doing("thinking…")
		ctx, cancel := context.WithCancel(loop.WithSound(context.Background(), wav))
		steer := make(chan string, 16)
		done := make(chan outcome, 1)
		t0 := time.Now()
		s.desk.Heard(strings.Join(said, " "))
		s.desk.Begin()
		go func() {
			reply, err := s.backend.Run(ctx, task, steer)
			done <- outcome{reply, err}
		}()
		var out outcome
		stopped, eof := false, false
		tick := time.NewTicker(300 * time.Millisecond)
	wait:
		for {
			permits := s.permits
			if s.reopen(); s.open != nil {
				permits = nil // one at a time
			}
			select {
			case q := <-permits: // the agent waits for it, and swoop perhaps for the agent
				s.put(q)
			case err := <-s.settled:
				s.settle(err)
			case j := <-s.results:
				s.meanwhile(j)
			case <-tick.C:
				s.deliver(steer)
			case out = <-done:
				break wait
			case <-s.stop:
				stopped = true
				cancel()
			case e := <-s.in:
				switch {
				case e.stop:
					stopped = true
					cancel()
				case e.eof:
					eof = true
					s.alone.Store(true)
				case s.answers(e):
				case speech.Filler(e.text, s.backend.Asking() || len(s.waiting()) > 0): // "okay", "wow": not worth interrupting work for
				case e.text != "":
					said = append(said, e.text)
					s.desk.Heard(e.text)
					if s.others != nil {
						s.others.Heard(e.text)
					}
					if s.others != nil {
						e.with = s.others.Open()
					}
					s.ui.Working(e.text)
					s.ui.Doing("thinking…")
					loop.AddSound(ctx, e.wav)
					select {
					case steer <- e.full():
					default:
					}
				}
			}
		}
		tick.Stop()
		cancel()
		if eof {
			s.in <- event{eof: true}
		}
		note := entry{At: t0, Alt: first.alt, Said: strings.Join(said, " / "), Reply: strings.TrimSpace(out.reply), Outcome: "done",
			Seconds: math.Round(time.Since(t0).Seconds()*10) / 10, Actions: s.desk.Deeds()}
		if cost, l := model.Spent(); len(cost) > 0 {
			note.Cost, note.Limits = cost, &l
		}
		held := s.held()
		if w, steps := model.Waited(); w.Turns > 0 { // Gemini's have no price, but take time all the same
			w.Planner = math.Round(held.Seconds()*10) / 10
			w.Paused = math.Round(s.backend.Paused().Seconds()*10) / 10
			note.Waits, note.Steps = &w, steps
		}
		switch {
		case stopped:
			note.Outcome = "stopped"
		case out.err != nil:
			note.Outcome = out.err.Error()
		}
		if note.Outcome == "done" && first.with == "" && len(said) == 1 && s.backend.Stretches() == 1 && !s.dry && note.Reply != "-" && !strings.HasSuffix(note.Reply, "?") {
			s.habits.learn(said[0], focus, s.desk.Script())
		}
		if note.Reply != "-" { // not meant for us, so not ours to keep
			s.past.add(note)
		}
		// Words that arrived too late to redirect the run are the next instruction.
		for len(steer) > 0 {
			next = append(next, event{text: <-steer})
		}
		if stopped {
			fmt.Fprintf(os.Stderr, "\r\033[K  stopped\n")
			if len(next) == 0 {
				return errStopped
			}
			continue
		}
		if out.err != nil {
			return out.err
		}
		r := strings.TrimSpace(out.reply)
		if r == "-" {
			r = ""
		} else {
			fmt.Printf("%s\n", r)
		}
		if len(next) == 0 {
			s.tell(r, false)
		}
		fmt.Fprintf(os.Stderr, "  done in %.1fs\n", time.Since(t0).Seconds())
	}
	return nil
}

// typed is a line that was written rather than said.
func typed(line string) event {
	if voice.OnlyStop(line) {
		return event{stop: true}
	}
	return event{text: line, hand: true}
}

func readLines(r io.Reader, out chan<- event) {
	s := bufio.NewScanner(r)
	for s.Scan() {
		if line := strings.TrimSpace(s.Text()); line != "" {
			out <- typed(line)
		}
	}
	out <- event{eof: true}
}

func shot(cfg desktop.Config, path string) error {
	if path == "" {
		return errors.New("usage: swoop shot FILE.jpg")
	}
	sys, err := host.Open()
	if err != nil {
		return err
	}
	defer sys.Close()
	desk, err := desktop.Open(cfg, sys)
	if err != nil {
		return err
	}
	defer desk.Close()
	o, err := desk.Observe(context.Background(), false, true)
	if err != nil {
		return err
	}
	return os.WriteFile(path, o.JPEG, 0o600)
}

// bench only looks; it never moves the pointer or presses a key.
func bench(cfg desktop.Config) error {
	sys, err := host.Open()
	if err != nil {
		return err
	}
	defer sys.Close()
	c, err := sys.Display(cfg.Output)
	if err != nil {
		return err
	}
	fw, fh := c.Size()
	w, h := screen.FitSize(fw, fh, cfg.MaxLong)
	ctx := context.Background()
	var grab, diff, enc, rtt []time.Duration
	var size int
	prev, err := c.Grab(ctx)
	if err != nil {
		return err
	}
	for range 60 {
		t0 := time.Now()
		f, err := c.Grab(ctx)
		if err != nil {
			return err
		}
		t1 := time.Now()
		screen.Diff(prev, f)
		t2 := time.Now()
		b, err := screen.Encode(f, image.Rect(0, 0, f.W, f.H), w, h, cfg.Quality)
		if err != nil {
			return err
		}
		t3 := time.Now()
		c.Sync()
		t4 := time.Now()
		grab, diff, enc, rtt = append(grab, t1.Sub(t0)), append(diff, t2.Sub(t1)), append(enc, t3.Sub(t2)), append(rtt, t4.Sub(t3))
		size, prev = len(b), f
	}
	fmt.Printf("%s %dx%d -> %dx%d jpeg, %d KB\n", c.Name(), fw, fh, w, h, size>>10)
	for _, r := range []struct {
		name string
		d    []time.Duration
	}{{"capture", grab}, {"change detection", diff}, {"downscale + jpeg", enc}, {"round trip to the system", rtt}} {
		slices.Sort(r.d)
		fmt.Printf("  %-22s p50 %6.2fms   p95 %6.2fms\n", r.name, ms(r.d[len(r.d)/2]), ms(r.d[len(r.d)*95/100]))
	}
	return nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
