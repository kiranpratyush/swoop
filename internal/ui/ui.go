// Package ui is what the user sees of swoop: a panel at the side of the screen and a
// pointer of its own. Everything is drawn here, in plain Go, into images; a Screen puts
// those images on a particular desktop. Porting to another system means one new Screen.
package ui

import (
	"image"
	"math"
	"strings"
	"sync"
	"time"
)

// Screen places small images above all windows. Clicks pass through them.
type Screen interface {
	// Panel shows img at the right-hand side of a monitor; nil removes it.
	Panel(monitor string, img *image.RGBA) error
	// Button shows img on top of the panel, inset from its top right corner; nil removes
	// it. This alone takes clicks. It is apart from the panel because that changes size,
	// which would pull the button from under the mouse.
	Button(monitor string, img *image.RGBA, right, top int) error
	// Clicked sets who is told of those clicks. It must not block.
	Clicked(func())
	// Pointer shows img with its tip at (x, y), in fractions of the monitor; nil removes it.
	Pointer(monitor string, img *image.RGBA, x, y float64) error
	// Edge shows img along one side of a monitor; nil removes it.
	Edge(monitor string, side Side, img *image.RGBA) error
	// Size is a monitor's size in the units images are drawn in.
	Size(monitor string) (w, h int)
	Close()
}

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
}

type state struct {
	monitor string
	mode    Mode
	muted   bool
	mic     bool   // there is a microphone to mute
	heard   string // the user's words
	doing   string // the latest action or thought
	reply   string
	failed  bool
	until   time.Time // when the reply goes away

	x, y    float64 // pointer
	pointer bool
	clicks  int
}

func New(scr Screen, monitor string) *UI {
	u := &UI{scr: scr, wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
	u.next.monitor = monitor
	go u.loop()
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

// Mutable puts a microphone button on the panel; toggle is called when it is clicked.
func (u *UI) Mutable(toggle func()) {
	if u != nil {
		u.scr.Clicked(toggle)
		u.change(func(s *state) { s.mic = true })
	}
}

// Hearing shows words as they are recognised.
func (u *UI) Hearing(text string) {
	u.change(func(s *state) { s.mode, s.heard, s.reply = Hearing, text, "" })
}

// Working shows that a request is being carried out.
func (u *UI) Working(request string) {
	u.change(func(s *state) { s.mode, s.heard, s.doing, s.reply = Working, request, "", "" })
}

func (u *UI) Doing(text string) { u.change(func(s *state) { s.doing = text }) }

// Idle ends a request, leaving its reply up long enough to read.
func (u *UI) Idle(reply string, failed bool) {
	u.change(func(s *state) {
		s.mode, s.doing, s.reply, s.failed, s.pointer = Listening, "", strings.TrimSpace(reply), failed, false
		s.until = time.Now().Add(8*time.Second + time.Duration(len(strings.Fields(reply)))*300*time.Millisecond)
	})
}

// Point moves swoop's pointer; x and y are fractions of the monitor.
func (u *UI) Point(monitor string, x, y float64, click bool) {
	u.change(func(s *state) {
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
	u.paint = newPainter() // reads fonts and colours, so not while anyone waits
	var shown state
	first, lit := true, false
	x, y := 0.5, 0.5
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
		moved := s.monitor != shown.monitor
		if moved && !first {
			u.scr.Button(shown.monitor, nil, 0, 0)
			u.scr.Panel(shown.monitor, nil)
			u.scr.Pointer(shown.monitor, nil, 0, 0)
			if lit {
				u.dark(shown.monitor)
				lit = false
			}
		}
		p, q := s, shown
		p.x, p.y, p.pointer, p.clicks, q.x, q.y, q.pointer, q.clicks = 0, 0, false, 0, 0, 0, false, 0
		if p != q || first {
			u.scr.Panel(s.monitor, u.paint.panel(s))
		}
		if s.mic && (!shown.mic || moved || s.muted != shown.muted) {
			u.scr.Button(s.monitor, u.paint.mic(s.muted), micInset, micInset)
		}
		if s.reply != "" {
			expire.Reset(time.Until(s.until))
		}
		if on := s.mode == Working; on && !lit {
			u.light(s.monitor)
			lit = true
		} else if lit && !on && s.mode != Hearing { // speaking over the work does not end it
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
