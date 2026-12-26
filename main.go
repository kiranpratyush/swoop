// Command swoop is a low-latency computer-use agent for Hyprland and other wlroots-style desktops.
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
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"swoop/internal/agent"
	"swoop/internal/apps/browser"
	"swoop/internal/apps/code"
	"swoop/internal/grammar"
	"swoop/internal/loop"
	"swoop/internal/screen"
	"swoop/internal/ui"
	"swoop/internal/voice"
	"swoop/internal/wl"
)

const usage = `swoop: a low-latency computer-use agent

  swoop [flags]            listen and do what you say (you can type too)
  swoop [flags] "task"     run one task and exit
  swoop stop               halt a running swoop (bind this to a key)
  swoop mute               turn its microphone off or on (bind this too)
  swoop mics [NAME]        show microphones and levels, or choose one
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
	model := flag.String("model", "claude-haiku-5-5", "model that acts; speed matters most here")
	brain := flag.String("brain", "claude-opus-5-6", "stronger model that plans and checks alongside; off for none")
	keep := flag.Bool("history", true, "remember requests and replies on this machine, so the planner learns what you usually mean")
	effort := flag.String("effort", "", "thinking effort of the acting model (low, medium, ...); empty is the fastest it allows")
	speech := flag.Bool("voice", true, "listen to the microphone; -voice=false for typing only")
	speak := flag.Bool("speak", false, "also say replies aloud")
	panel := flag.Bool("panel", true, "show a panel at the side of the screen, and a pointer of its own")
	source := flag.String("mic", "", "microphone to use: any part of its name, see swoop mics")
	mute := flag.Bool("mute", false, "start with the microphone muted; toggle with swoop mute")
	pause := flag.Duration("pause", 400*time.Millisecond, "silence that ends what you are saying")
	output := flag.String("output", "", "output to control, e.g. DP-3; default is the focused one")
	size := flag.Int("size", 1280, "long edge of screenshots in pixels")
	quality := flag.Int("quality", 75, "JPEG quality")
	turns := flag.Int("max-turns", 40, "stop after this many model turns")
	trace := flag.String("trace", "", "append per-turn timings to this JSONL file")
	dry := flag.Bool("dry-run", false, "print actions without performing them")
	takeover := flag.Bool("takeover", true, "stop when you move the mouse")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage); flag.PrintDefaults() }
	flag.Parse()

	dcfg := agent.DesktopConfig{Output: *output, MaxLong: *size, Quality: *quality, Takeover: *takeover, DryRun: *dry}
	switch flag.Arg(0) {
	case "stop":
		return signalRunning(syscall.SIGINT)
	case "mute":
		return signalRunning(syscall.SIGUSR1)
	case "mics":
		return mics(flag.Arg(1))
	case "bench":
		return bench(dcfg)
	case "shot":
		return shot(dcfg, flag.Arg(1))
	}
	task := strings.Join(flag.Args(), " ")

	editor, web := code.New(), browser.New()
	defer editor.Close()
	defer web.Close()
	desk, err := agent.OpenDesktop(dcfg, editor, web)
	if err != nil {
		return err
	}
	defer desk.Close()
	acfg := agent.Config{Model: *model, MaxTurns: *turns, Effort: *effort, Log: os.Stderr, Extra: agent.AppList() + desk.ControlHint()}
	if *trace != "" {
		f, err := os.OpenFile(*trace, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		acfg.Trace = f
	}
	useVoice := *speech && task == ""
	if useVoice {
		acfg.Extra += voiceHint
	}
	var past *history
	if *keep && !*dry {
		past = openHistory()
	}
	backend, name, err := open(*via, acfg, desk, *brain, past)
	if err != nil {
		return err
	}
	defer backend.Close()
	go backend.Warm(context.Background())
	if err := os.WriteFile(pidFile(), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return err
	}
	defer os.Remove(pidFile())

	s := &session{backend: backend, desk: desk, editor: editor, past: past, in: make(chan event, 16), sig: make(chan os.Signal, 4)}
	signal.Notify(s.sig, os.Interrupt, syscall.SIGTERM)
	if *panel {
		if scr, err := ui.NewWayland(); err == nil { // elsewhere the terminal has to do
			s.ui = ui.New(scr, desk.OutputName())
			defer s.ui.Close()
			desk.OnAction, desk.OnPoint = s.ui.Doing, s.ui.Point
			web.Ask = s.ui.Doing
		}
	}
	go web.Warm()
	s.dry = *dry
	w, h := desk.Size()
	who := *model
	if *brain != "off" && *brain != "" {
		who += " with " + *brain + " planning"
	}
	fmt.Fprintf(os.Stderr, "swoop: %s at %dx%d, %s, via %s\n", desk.OutputName(), w, h, who, name)
	if task != "" {
		go readLines(os.Stdin, s.in)
		return s.work(event{text: task})
	}
	if useVoice {
		if err := s.listen(*source, *pause, *mute, *speak); err != nil {
			return fmt.Errorf("%w (or use -voice=false)", err)
		}
		fmt.Fprintln(os.Stderr, "Listening. Speak or type; say \"stop\" to halt.")
	}
	go readLines(os.Stdin, s.in)
	return s.loop()
}

const voiceHint = `
- The user talks to you; messages are speech transcripts and may contain misheard words. Judge what was meant from the screen. If a message is clearly not addressed to you (background talk, a video), do nothing and reply with just "-".
- Two speech recognisers listen. When they disagree you get both versions: neither is reliable, so work out from the open file, the page and common sense what was said ("mainstream arcs" is "main string args").
- Your replies appear in a small panel: at most 12 words, no markdown.`

func open(via string, cfg agent.Config, desk *agent.Desktop, brain string, past *history) (loop.Hands, string, error) {
	think := brain != "" && brain != "off"
	prompt := loop.PlannerPrompt + past.prompt()
	if via == "auto" {
		via = "claude"
		if _, err := exec.LookPath("claude"); err != nil || os.Getenv("ANTHROPIC_API_KEY") != "" {
			via = "api"
		}
	}
	switch via {
	case "claude":
		b, err := agent.NewClaudeCLI(cfg, desk)
		if err != nil || !think {
			return b, "the claude CLI", err
		}
		m, err := agent.NewCLIMind(brain, "", prompt)
		if err != nil {
			b.Close()
			return nil, "", err
		}
		return loop.NewPair(b, m, desk, cfg.Log), "the claude CLI", nil
	case "api":
		client := anthropic.NewClient()
		b := agent.New(cfg, client, desk)
		if !think {
			return b, "the API", nil
		}
		return loop.NewPair(b, agent.NewAPIMind(brain, "", prompt, client), desk, cfg.Log), "the API", nil
	}
	return nil, "", fmt.Errorf("unknown -via %q", via)
}

type event struct {
	text string
	alt  string // what the other recogniser heard
	stop bool
	eof  bool
}

// session joins everything the user can say or type into one stream of instructions.
type session struct {
	backend loop.Hands
	desk    *agent.Desktop
	editor  *code.Code
	past    *history // nil with -history=false
	in      chan event
	dry     bool
	sig     chan os.Signal
	spk     *voice.Speaker // nil unless -speak
	ui      *ui.UI         // nil with -panel=false
	second  *voice.Refiner
	lis     *voice.Listener
}

func (s *session) listen(source string, pause time.Duration, muted, speak bool) error {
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
	if s.second, err = voice.LoadRefiner(); err != nil {
		return err
	}
	if s.second == nil {
		fmt.Fprintln(os.Stderr, "Run ./setup-voice.sh to add the second speech model: much better at code.")
	}
	s.lis = &voice.Listener{Rec: rec, EndSilence: pause, Second: s.second}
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
	toggle := make(chan os.Signal, 1)
	signal.Notify(toggle, syscall.SIGUSR1)
	go func() {
		for range toggle {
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
				fmt.Fprintf(os.Stderr, "\r\033[K  … %s", e.Text)
			case voice.Stop:
				if s.spk != nil {
					s.spk.Quiet()
				}
				s.in <- event{stop: true}
			case voice.Final:
				fmt.Fprintf(os.Stderr, "\r\033[K> %s  (heard %dms after you stopped)\n", e.Text, e.Lag.Milliseconds())
				fresh = true
				s.in <- event{text: e.Text, alt: e.Alt}
			}
		})
		fmt.Fprintln(os.Stderr, "\r\033[Kmicrophone closed", errText(err))
	}()
	return nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *session) loop() error {
	for {
		if s.lis == nil {
			fmt.Fprint(os.Stderr, "> ")
		}
		select {
		case <-s.sig:
			fmt.Fprintln(os.Stderr)
			return nil
		case e := <-s.in:
			if e.eof && s.lis == nil {
				return nil
			}
			if e.text == "" {
				continue
			}
			if s.quick(e) {
				continue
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

// tell shows a reply where the user is looking, not only in the terminal.
func (s *session) tell(text string, failed bool) {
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
	if e.alt == "" {
		return e.text
	}
	return fmt.Sprintf("%s\n(The other recogniser heard: %q)", e.text, e.alt)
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

// quick carries out a fixed command at once, without a model.
func (s *session) quick(e event) bool {
	w := s.desk.Focused()
	inEditor := strings.Contains(strings.ToLower(w.Class), "code")
	for _, said := range []string{e.text, e.alt} {
		c, ok := grammar.Match(said, inEditor)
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
			} else if _, err = s.desk.Do(ctx, c.Action, raw); err != nil {
				return false
			}
		}
		fmt.Fprintf(os.Stderr, "  %s: done in %dms\n", c.Say, time.Since(t0).Milliseconds())
		s.ui.Idle("✓ "+c.Say, false)
		return true
	}
	return false
}

var errStopped = errors.New("stopped")

// work runs one instruction. Anything said meanwhile redirects it; "stop" ends it.
func (s *session) work(first event) error {
	type outcome struct {
		reply string
		err   error
	}
	home := s.desk.Home()
	defer home()
	for next := []event{first}; len(next) > 0; {
		var said, full []string
		for _, e := range next {
			said, full = append(said, e.text), append(full, e.full())
		}
		task := strings.Join(full, " ")
		next = nil
		s.ui.Working(strings.Join(said, " "))
		ctx, cancel := context.WithCancel(context.Background())
		steer := make(chan string, 16)
		done := make(chan outcome, 1)
		t0 := time.Now()
		s.desk.Heard(strings.Join(said, " "))
		go func() {
			reply, err := s.backend.Run(ctx, task, steer)
			done <- outcome{reply, err}
		}()
		var out outcome
		stopped, eof := false, false
	wait:
		for {
			select {
			case out = <-done:
				break wait
			case <-s.sig:
				stopped = true
				cancel()
			case e := <-s.in:
				switch {
				case e.stop:
					stopped = true
					cancel()
				case e.eof:
					eof = true
				case e.text != "":
					said = append(said, e.text)
					s.desk.Heard(e.text)
					s.ui.Working(e.text)
					select {
					case steer <- e.full():
					default:
					}
				}
			}
		}
		cancel()
		if eof {
			s.in <- event{eof: true}
		}
		note := entry{At: t0, Said: strings.Join(said, " / "), Reply: strings.TrimSpace(out.reply), Outcome: "done",
			Seconds: math.Round(time.Since(t0).Seconds()*10) / 10, Actions: s.desk.Deeds()}
		switch {
		case stopped:
			note.Outcome = "stopped"
		case out.err != nil:
			note.Outcome = out.err.Error()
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

func readLines(r io.Reader, out chan<- event) {
	s := bufio.NewScanner(r)
	for s.Scan() {
		if line := strings.TrimSpace(s.Text()); line != "" {
			out <- event{text: line}
		}
	}
	out <- event{eof: true}
}

func pidFile() string { return filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "swoop.pid") }

func signalRunning(sig syscall.Signal) error {
	b, err := os.ReadFile(pidFile())
	if err != nil {
		return errors.New("swoop is not running")
	}
	pid, err := strconv.Atoi(string(b))
	if err != nil || pid <= 1 {
		return errors.New("bad pid file")
	}
	// Guard against a stale file whose pid now belongs to something else.
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil || !strings.HasPrefix(filepath.Base(exe), "swoop") {
		return errors.New("swoop is not running")
	}
	return syscall.Kill(pid, sig)
}

func shot(cfg agent.DesktopConfig, path string) error {
	if path == "" {
		return errors.New("usage: swoop shot FILE.jpg")
	}
	desk, err := agent.OpenDesktop(cfg)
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
func bench(cfg agent.DesktopConfig) error {
	conn, err := wl.Connect()
	if err != nil {
		return err
	}
	defer conn.Close()
	out := conn.Outputs[0]
	for _, o := range conn.Outputs {
		if o.Name == cfg.Output {
			out = o
		}
	}
	c, err := screen.New(conn, out)
	if err != nil {
		return err
	}
	w, h := screen.FitSize(out.W, out.H, cfg.MaxLong)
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
		conn.Sync()
		t4 := time.Now()
		grab, diff, enc, rtt = append(grab, t1.Sub(t0)), append(diff, t2.Sub(t1)), append(enc, t3.Sub(t2)), append(rtt, t4.Sub(t3))
		size, prev = len(b), f
	}
	fmt.Printf("%s %dx%d -> %dx%d jpeg, %d KB\n", out.Name, out.W, out.H, w, h, size>>10)
	for _, r := range []struct {
		name string
		d    []time.Duration
	}{{"capture", grab}, {"change detection", diff}, {"downscale + jpeg", enc}, {"compositor round trip", rtt}} {
		slices.Sort(r.d)
		fmt.Printf("  %-22s p50 %6.2fms   p95 %6.2fms\n", r.name, ms(r.d[len(r.d)/2]), ms(r.d[len(r.d)*95/100]))
	}
	return nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
