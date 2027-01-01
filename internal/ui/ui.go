// Package ui is what the user sees of swoop: a panel at the side of the screen and a
// pointer of its own. Everything is drawn here, in plain Go, into images; a Screen puts
// those images on a particular desktop. Porting to another system means one new Screen.
package ui

import (
	"context"
	"image"
	"math"
	"strings"
	"sync"
	"time"
)

// Screen places small images above all windows. Clicks pass through them.
type Screen interface {
	// Panel shows img at the right-hand side of a monitor; nil removes it.
	// low is for the bottom of the monitor.
	Panel(monitor string, img *image.RGBA, low bool) error
	// Button shows img on top of the panel, inset from its top right corner; nil removes
	// it. Buttons alone take clicks. They are apart from the panel because that changes
	// size, which would pull them from under the mouse.
	Button(which Button, monitor string, img *image.RGBA, right, top int, low bool) error
	// Clicked sets who is told of those clicks. It must not block.
	Clicked(func(Button))
	// Keyboard gives the panel, which must be on show, all that the user types; nil hands
	// the keyboard back to the window that had it, and has done so when it returns.
	// Typed must not block.
	Keyboard(typed func(Stroke)) error
	Look() Look
	// Clipboard is the text on it.
	Clipboard() string
	// Pointer shows img with its tip at (x, y), in fractions of the monitor; nil removes it.
	Pointer(monitor string, img *image.RGBA, x, y float64) error
	// Edge shows img along one side of a monitor; nil removes it.
	Edge(monitor string, side Side, img *image.RGBA) error
	// Size is a monitor's size in the units images are drawn in.
	Size(monitor string) (w, h int)
	Close()
}

type Button int

const (
	Mic Button = iota
	Keys
	Halt
	Deny // this and Allow answer a question
	Allow
	Buttons
)

type Side int

const (
	Top Side = iota
	Bottom
	Left
	Right
	Sides
)

type Mode int

const (
	Listening Mode = iota
	Hearing
	Working
	Muted
)

// UI keeps the panel current. It draws only when something changes, on its own
// goroutine, so no caller ever waits for it. A nil *UI does nothing.
type UI struct {
	scr   Screen
	paint *painter
	mu    sync.Mutex
	next  state
	wake  chan struct{}
	quit  chan struct{}
	done  chan struct{}

	strokes chan Stroke
	toggle  func() // the microphone
	halt    func()
	answer  func(yes bool)
	send    func(string)  // what was typed
	free    chan struct{} // closed while nobody is typing
}

type state struct {
	monitor string
	mode    Mode
	muted   bool
	trusted bool   // it does not ask before it acts
	mic     bool   // there is a microphone to mute
	stops   bool   // the work can be stopped with a button
	deaf    bool   // there should be a microphone, but it does not work
	press   labels // the shortcuts, as they are printed on keys
	taught  bool   // the user knows how to type here
	heard   string // the user's words
	doing   string // the latest action or thought
	reply   string
	beside  string   // what other agents are doing, a line for each
	ask     Question // for the user to decide; zero if there is none
	failed  bool
	until   time.Time // when the reply goes away

	keys   bool // typing is possible
	typing bool
	field  field
	sent   string // to be passed on once the keyboard is back where it was

	x, y    float64 // pointer
	pointer bool
	clicks  int
	low     bool // the panel is at the bottom, out of the way
}

// labels are the shortcuts of the buttons; empty where there is none.
type labels struct{ typing, mute, stop string }

func New(scr Screen, monitor string) *UI {
	u := &UI{scr: scr, wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{}),
		strokes: make(chan Stroke, 256), free: make(chan struct{})}
	close(u.free)
	scr.Clicked(u.clicked)
	u.next.monitor = monitor
	go u.loop()
	go u.listen()
	u.poke()
	return u
}

func (u *UI) change(f func(*state)) {
	if u == nil {
		return
	}
	u.mu.Lock()
	f(&u.next)
	u.mu.Unlock()
	u.poke()
}

func (u *UI) poke() {
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

func (u *UI) Monitor(name string) { u.change(func(s *state) { s.monitor = name }) }
func (u *UI) Mute(on bool)        { u.change(func(s *state) { s.muted = on }) }

// Trust shows that swoop does not ask before it acts.
func (u *UI) Trust(on bool) { u.change(func(s *state) { s.trusted = on }) }

// Mutable puts a microphone button on the panel; toggle is called when it is clicked.
func (u *UI) Mutable(toggle func()) {
	if u != nil {
		u.change(func(s *state) { u.toggle, s.mic = toggle, true })
	}
}

// Stoppable puts a button on the panel while swoop works; stop is called when it is clicked.
func (u *UI) Stoppable(stop func()) {
	if u != nil {
		u.change(func(s *state) { u.halt, s.stops = stop, true })
	}
}

// Shortcuts has the panel name the keys that do the same as its buttons, such as
// "Ctrl+Alt+M". Those that do not work are empty.
func (u *UI) Shortcuts(typing, mute, stop string) {
	u.change(func(s *state) { s.press = labels{typing, mute, stop} })
}

// Deaf shows that there is no microphone to listen to, and why.
func (u *UI) Deaf(why string) {
	u.change(func(s *state) { s.deaf, s.mic, s.muted = true, false, false })
	u.Idle(why, true)
}

// Question is something the user has to allow. Text is shown whole and as it is.
type Question struct {
	Title, Text, Place string

	note string // instead of the hint
}

// Answered is told which button the user clicks to answer a question.
func (u *UI) Answered(f func(yes bool)) {
	if u != nil {
		u.change(func(*state) { u.answer = f })
	}
}

// Ask puts a question, with buttons to answer it, in place of everything else. The zero
// Question takes it away.
func (u *UI) Ask(q Question) {
	u.change(func(s *state) {
		if s.ask = q; q != (Question{}) {
			u.typing(s, false)
		}
	})
}

// Insist adds to an open question why it is still open.
func (u *UI) Insist(why string) {
	u.change(func(s *state) {
		if s.ask != (Question{}) {
			s.ask.note = why
		}
	})
}

func (u *UI) clicked(b Button) {
	if b == Keys {
		u.Type()
		return
	}
	u.mu.Lock()
	if b == Deny || b == Allow {
		f := u.answer
		u.mu.Unlock()
		if f != nil {
			f(b == Allow)
		}
		return
	}
	f := u.toggle
	if b == Halt {
		f = u.halt
	}
	u.mu.Unlock()
	if f != nil {
		f()
	}
}

// Typable puts a keyboard button on the panel; send gets each line that is typed, once the
// keyboard is back with the window that had it.
func (u *UI) Typable(send func(string)) {
	if u != nil {
		u.change(func(s *state) { u.send, s.keys = send, true })
	}
}

// Type opens the line to type in, or closes it. What was typed so far stays.
func (u *UI) Type() {
	u.change(func(s *state) {
		if s.keys && s.sent == "" && s.ask == (Question{}) {
			u.typing(s, !s.typing)
		}
	})
}

// typing must be called with the lock held.
func (u *UI) typing(s *state, on bool) {
	if on && !s.typing {
		select {
		case <-u.free:
			u.free = make(chan struct{})
		default: // the last time is just ending
		}
	}
	s.typing = on
	s.taught = s.taught || on
}

// Typed waits until the user has finished typing here, because until then keys that swoop
// presses would end up between theirs.
func (u *UI) Typed(ctx context.Context) error {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	free := u.free
	u.mu.Unlock()
	select {
	case <-free:
		return nil
	default:
	}
	select {
	case <-free:
		return nil
	case <-u.quit:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// forgotten is after how long without a key the line closes by itself.
const forgotten = 45 * time.Second

// listen edits the line.
func (u *UI) listen() {
	idle := time.NewTimer(time.Hour)
	for {
		select {
		case <-u.quit:
			return
		case <-idle.C:
			u.change(func(s *state) { u.typing(s, false) })
		case k := <-u.strokes:
			idle.Reset(forgotten)
			clip := ""
			if k.Ctrl && strings.EqualFold(k.Name, "v") {
				clip = u.scr.Clipboard()
			}
			u.change(func(s *state) {
				switch {
				case !s.typing:
				case k.Name == "Escape":
					u.typing(s, false)
				case k.Name == "Return" || k.Name == "KP_Enter":
					s.sent, s.field = strings.TrimSpace(s.field.text), field{}
					u.typing(s, false)
				default:
					s.field = s.field.press(k, func() string { return clip })
				}
			})
		}
	}
}

func (u *UI) stroke(k Stroke) {
	select {
	case u.strokes <- k:
	default:
	}
}

// Hearing shows words as they are recognised.
func (u *UI) Hearing(text string) {
	u.change(func(s *state) {
		s.mode, s.heard, s.reply = Hearing, text, ""
		if s.field.text == "" { // they speak instead
			u.typing(s, false)
		}
	})
}

// Working shows that a request is being carried out.
func (u *UI) Working(request string) {
	u.change(func(s *state) { s.mode, s.heard, s.doing, s.reply = Working, request, "", "" })
}

func (u *UI) Doing(text string) { u.change(func(s *state) { s.doing = text }) }

// Beside shows what goes on beside the work here, until it is empty.
func (u *UI) Beside(text string) { u.change(func(s *state) { s.beside = text }) }

// Idle ends a request, leaving its reply up long enough to read.
func (u *UI) Idle(reply string, failed bool) {
	u.change(func(s *state) {
		s.mode, s.doing, s.reply, s.failed, s.pointer, s.low = Listening, "", strings.TrimSpace(reply), failed, false, false
		s.until = time.Now().Add(8*time.Second + time.Duration(len(strings.Fields(reply)))*300*time.Millisecond)
	})
}

// over reports whether a place is where the panel may be, at the top or at the bottom.
func over(w, h int, x, y float64, low bool) bool {
	if low {
		y = 1 - y
	}
	return float64(w)*(1-x) < Width && float64(h)*y < Height
}

// The panel keeps to so much of its corner while swoop works.
const (
	Width  = panelWidth + 20
	Height = 210
)

// Low reports whether the panel is at the bottom of the monitor. It goes there, and back,
// when swoop's pointer comes to where it is: what it covers may be needed.
func (u *UI) Low() bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.next.low
}

// Point moves swoop's pointer; x and y are fractions of the monitor.
func (u *UI) Point(monitor string, x, y float64, click bool) {
	if u == nil {
		return
	}
	w, h := u.scr.Size(monitor)
	u.change(func(s *state) {
		if h > 3*Height && !s.typing && s.ask == (Question{}) && over(w, h, x, y, s.low) {
			s.low = !s.low
		}
		s.monitor, s.x, s.y, s.pointer = monitor, x, y, true
		if click {
			s.clicks++
		}
	})
}

func (u *UI) Close() {
	if u == nil {
		return
	}
	close(u.quit)
	<-u.done
	u.scr.Close()
}

func (u *UI) loop() {
	defer close(u.done)
	u.paint = newPainter(u.scr.Look()) // reads fonts and colours, so not while anyone waits
	var shown state
	first, lit := true, false
	var on [Buttons]placed
	x, y, high := 0.5, 0.5, 0
	expire := time.NewTimer(time.Hour)
	for {
		select {
		case <-u.quit:
			return
		case <-expire.C:
			u.change(func(s *state) {
				if s.mode == Listening && !time.Now().Before(s.until) {
					s.reply, s.heard = "", ""
				}
			})
		case <-u.wake:
		}
		u.mu.Lock()
		s := u.next
		u.mu.Unlock()
		moved := s.monitor != shown.monitor || s.low != shown.low
		if moved && !first {
			for b := range Buttons {
				u.scr.Button(b, shown.monitor, nil, 0, 0, false)
				on[b] = placed{}
			}
			u.scr.Panel(shown.monitor, nil, false)
			u.scr.Pointer(shown.monitor, nil, 0, 0)
			if lit {
				u.dark(shown.monitor)
				lit = false
			}
		}
		p, q := s, shown
		p.x, p.y, p.pointer, p.clicks, q.x, q.y, q.pointer, q.clicks = 0, 0, false, 0, 0, 0, false, 0
		was := high
		if p != q || first {
			img := u.paint.panel(s)
			high = img.Rect.Dy()
			u.scr.Panel(s.monitor, img, s.low)
		}
		for b, want := range u.paint.buttons(s) {
			if want == on[b] && !(s.low && high != was && want.img != nil) { // at the bottom they move with its height
				continue
			}
			on[b] = want
			down := micInset
			if s.low && want.img != nil {
				down = high - micInset - want.img.Rect.Dy()
			}
			u.scr.Button(Button(b), s.monitor, want.img, want.right, down, s.low)
		}
		if s.typing && (!shown.typing || moved) {
			if err := u.scr.Keyboard(u.stroke); err != nil {
				u.change(func(s *state) { u.typing(s, false) })
			}
			u.stroke(Stroke{}) // starts the clock
		} else if !s.typing {
			if shown.typing {
				u.scr.Keyboard(nil)
			}
			u.settle(s.sent)
		}
		if s.reply != "" {
			expire.Reset(time.Until(s.until))
		}
		if busy := s.mode == Working; busy && !lit {
			u.light(s.monitor)
			lit = true
		} else if lit && !busy && s.mode != Hearing { // speaking over the work does not end it
			u.dark(s.monitor)
			lit = false
		}
		switch {
		case !s.pointer && shown.pointer:
			u.scr.Pointer(s.monitor, nil, 0, 0)
		case s.pointer && (!shown.pointer || moved || s.x != shown.x || s.y != shown.y || s.clicks != shown.clicks):
			if shown.pointer && !moved {
				u.glide(s.monitor, x, y, s.x, s.y)
			}
			if s.clicks != shown.clicks {
				for _, img := range u.paint.pointer[1:] {
					u.scr.Pointer(s.monitor, img, s.x, s.y)
					time.Sleep(32 * time.Millisecond)
				}
			}
			u.scr.Pointer(s.monitor, u.paint.pointer[0], s.x, s.y)
			x, y = s.x, s.y
		}
		shown, first = s, false
	}
}

// settle ends the typing, now that the keyboard is back where it was.
func (u *UI) settle(sent string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.next.typing {
		return // again already
	}
	select {
	case <-u.free:
	default:
		close(u.free)
	}
	if sent != "" {
		u.next.sent = ""
		go u.send(sent)
	}
}

// light brings up a glow around the monitor: swoop has the controls.
func (u *UI) light(monitor string) {
	w, h := u.scr.Size(monitor)
	if w < 4*GlowWidth || h < 4*GlowWidth {
		return
	}
	for _, k := range []float64{0.3, 0.65, 1} {
		for side := range Sides {
			u.scr.Edge(monitor, side, u.paint.glow(side, w, h, k))
		}
		if k < 1 {
			time.Sleep(25 * time.Millisecond)
		}
	}
}

func (u *UI) dark(monitor string) {
	for side := range Sides {
		u.scr.Edge(monitor, side, nil)
	}
}

// glide is only for show: the real click has already happened by the time it starts.
func (u *UI) glide(monitor string, x0, y0, x1, y1 float64) {
	if math.Hypot(x1-x0, y1-y0) < 0.01 {
		return
	}
	steps := 8 + int(14*min(1, math.Hypot(x1-x0, y1-y0)))
	img := u.paint.pointer[0]
	for i := 1; i < steps; i++ {
		t := float64(i) / float64(steps)
		t = 1 - (1-t)*(1-t)*(1-t)
		u.scr.Pointer(monitor, img, x0+(x1-x0)*t, y0+(y1-y0)*t)
		time.Sleep(11 * time.Millisecond)
	}
}
