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

// Screen places small click-through images above all windows.
type Screen interface {
	// Panel shows img at the right-hand side of a monitor; nil removes it.
	Panel(monitor string, img *image.RGBA) error
	// Pointer shows img with its tip at (x, y), in fractions of the monitor; nil removes it.
	Pointer(monitor string, img *image.RGBA, x, y float64) error
	Close()
}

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
	first := true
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
			u.scr.Panel(shown.monitor, nil)
			u.scr.Pointer(shown.monitor, nil, 0, 0)
		}
		p, q := s, shown
		p.x, p.y, p.pointer, p.clicks, q.x, q.y, q.pointer, q.clicks = 0, 0, false, 0, 0, 0, false, 0
		if p != q || first {
			u.scr.Panel(s.monitor, u.paint.panel(s))
		}
		if s.reply != "" {
			expire.Reset(time.Until(s.until))
		}
		switch {
		case !s.pointer && shown.pointer:
			u.scr.Pointer(s.monitor, nil, 0, 0)
		case s.pointer && (!shown.pointer || moved || s.x != shown.x || s.y != shown.y || s.clicks != shown.clicks):
			if shown.pointer && !moved {
				u.glide(s.monitor, x, y, s.x, s.y)
			}
			if s.clicks != shown.clicks {
				u.scr.Pointer(s.monitor, u.paint.pointer(true), s.x, s.y)
				time.Sleep(90 * time.Millisecond)
			}
			u.scr.Pointer(s.monitor, u.paint.pointer(false), s.x, s.y)
			x, y = s.x, s.y
		}
		shown, first = s, false
	}
}

// glide is only for show: the real click has already happened by the time it starts.
func (u *UI) glide(monitor string, x0, y0, x1, y1 float64) {
	if math.Hypot(x1-x0, y1-y0) < 0.01 {
		return
	}
	const steps = 9
	img := u.paint.pointer(false)
	for i := 1; i < steps; i++ {
		t := float64(i) / steps
		t = 1 - (1-t)*(1-t)*(1-t)
		u.scr.Pointer(monitor, img, x0+(x1-x0)*t, y0+(y1-y0)*t)
		time.Sleep(12 * time.Millisecond)
	}
}
