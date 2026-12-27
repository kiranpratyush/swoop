//go:build windows

package windows

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	xdraw "golang.org/x/image/draw"
	win "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"swoop/internal/ui"
)

// overlay is a Screen made of layered windows, which belong to one thread that does nothing
// else.
type overlay struct {
	thread uint32
	jobs   chan func()

	panel, arrow *sheet
	edges        [ui.Sides]*sheet

	mu      sync.Mutex
	buttons [ui.Buttons]*sheet
	clicked func(ui.Button)
	typed   func(ui.Stroke)
	before  uintptr // the window that had the keyboard
	half    uint16  // the first half of a character outside the basic plane
}

// theOverlay is the only one: Windows calls back a plain function.
var theOverlay *overlay

type windowClass struct {
	size, style                        uint32
	proc                               uintptr
	extraClass, extraWindow            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	small                              uintptr
}

type message struct {
	window         uintptr
	id             uint32
	wparam, lparam uintptr
	time           uint32
	at             point
	_              uint32
}

const (
	wmKillFocus     = 0x08
	wmSetCursor     = 0x20
	wmMouseActivate = 0x21
	wmKeyDown       = 0x100
	wmChar          = 0x102
	wmLeftDown      = 0x201
	wmApp           = 0x8000
	className       = "swoop-panel"
)

func newPanel() (ui.Screen, error) {
	o := &overlay{jobs: make(chan func(), 64)}
	theOverlay = o
	ready := make(chan error, 1)
	go o.run(ready)
	return o, <-ready
}

func (o *overlay) run(ready chan<- error) {
	runtime.LockOSThread()
	o.thread = win.GetCurrentThreadId()
	c := windowClass{proc: win.NewCallback(heard), name: wide(className)}
	c.size = uint32(unsafe.Sizeof(c))
	if r, _, err := registerClass.Call(ptr(&c)); r == 0 {
		ready <- failed("RegisterClass", r, err)
		return
	}
	var m message
	peekMessage.Call(ptr(&m), 0, 0, 0, 0) // makes the queue
	ready <- nil
	for {
		r, _, _ := getMessage.Call(ptr(&m), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		if m.window == 0 && m.id == wmApp {
			for len(o.jobs) > 0 {
				(<-o.jobs)()
			}
			continue
		}
		translate.Call(ptr(&m))
		dispatch.Call(ptr(&m))
	}
}

// do runs f on the thread of the windows.
func (o *overlay) do(f func() error) error {
	done := make(chan error, 1)
	o.jobs <- func() { done <- f() }
	postThread.Call(uintptr(o.thread), wmApp, 0, 0)
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		return errors.New("the panel does not answer")
	}
}

func (o *overlay) Close() {
	o.do(func() error {
		const quit = 0x12
		postThread.Call(uintptr(o.thread), quit, 0, 0)
		return nil
	})
}

func (o *overlay) which(h uintptr) (ui.Button, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for b, s := range o.buttons {
		if s != nil && s.h == h {
			return ui.Button(b), true
		}
	}
	return 0, false
}

func heard(h, msg, wp, lp uintptr) uintptr {
	o := theOverlay
	b, isButton := o.which(h)
	o.mu.Lock()
	clicked, typed := o.clicked, o.typed
	o.mu.Unlock()
	switch {
	case isButton && msg == wmLeftDown && clicked != nil:
		clicked(b)
		return 0
	case isButton && msg == wmSetCursor:
		const hand = 32649
		c, _, _ := loadCursor.Call(0, hand)
		useCursor.Call(c)
		return 1
	case isButton && msg == wmMouseActivate:
		const noActivate = 3
		return noActivate
	case typed != nil && o.key(msg, wp, typed):
		return 0
	}
	r, _, _ := defWindow.Call(h, msg, wp, lp)
	return r
}

var named = map[uintptr]string{8: "BackSpace", 13: "Return", 27: "Escape", 0x23: "End", 0x24: "Home", 0x25: "Left", 0x27: "Right", 0x2E: "Delete"}

// key passes on what is typed. Characters come from Windows as finished text, so layouts
// and dead keys are its business.
func (o *overlay) key(msg, wp uintptr, typed func(ui.Stroke)) bool {
	down := func(vk uintptr) bool { r, _, _ := keyState.Call(vk); return r&0x8000 != 0 }
	switch msg {
	case wmKillFocus: // they turned to another window
		typed(ui.Stroke{Name: "Escape"})
	case wmKeyDown:
		ctrl := down(0x11) && !down(0x12) // both together are AltGr
		if n := named[wp]; n != "" {
			typed(ui.Stroke{Name: n, Ctrl: ctrl})
			return true
		}
		if ctrl && wp >= 'A' && wp <= 'Z' {
			typed(ui.Stroke{Name: strings.ToLower(string(rune(wp))), Ctrl: true})
			return true
		}
	case wmChar:
		u := uint16(wp)
		switch {
		case utf16.IsSurrogate(rune(u)) && o.half == 0:
			o.half = u
		case o.half != 0:
			typed(ui.Stroke{Text: string(utf16.DecodeRune(rune(o.half), rune(u)))})
			o.half = 0
		case u >= ' ' && u != 0x7F:
			typed(ui.Stroke{Text: string(rune(u))})
		}
		return true
	}
	return false
}

// sheet is one window with a picture on it.
type sheet struct {
	h   uintptr
	img *image.RGBA
	bmp *bitmap
}

func sheetWith(ex uintptr) (*sheet, error) {
	const popup = 0x80000000
	h, _, err := createWindow.Call(ex|exLayered|exTopmost|exToolWindow, ptr(wide(className)), ptr(wide("swoop")), popup, 0, 0, 1, 1, 0, 0, 0, 0)
	if err := failed("CreateWindow", h, err); err != nil {
		return nil, err
	}
	const notInCaptures = 0x11 // from Windows 10 2004; before that swoop sees its own panel
	setAffinity.Call(h, notInCaptures)
	return &sheet{h: h}, nil
}

func (s *sheet) remove() *sheet {
	if s != nil {
		destroyWindow.Call(s.h)
		s.bmp.free()
	}
	return nil
}

// show puts the picture up with its top left corner at (x, y), enlarged by scale.
func (s *sheet) show(img *image.RGBA, x, y int, scale float64) error {
	w, h := int(float64(img.Rect.Dx())*scale+0.5), int(float64(img.Rect.Dy())*scale+0.5)
	if s.img != img || s.bmp == nil || s.bmp.w != w || s.bmp.h != h {
		if s.bmp == nil || s.bmp.w != w || s.bmp.h != h {
			b, err := newBitmap(w, h)
			if err != nil {
				return err
			}
			s.bmp.free()
			s.bmp = b
		}
		src := img
		if scale != 1 {
			src = image.NewRGBA(image.Rect(0, 0, w, h))
			xdraw.CatmullRom.Scale(src, src.Rect, img, img.Rect, xdraw.Src, nil)
		}
		for y := range h {
			from, to := src.Pix[y*src.Stride:], s.bmp.pix[y*w*4:]
			for x := 0; x < w*4; x += 4 {
				to[x], to[x+1], to[x+2], to[x+3] = from[x+2], from[x+1], from[x], from[x+3]
			}
		}
		gdiFlush.Call()
		s.img = img
	}
	at, zero, sz := point{int32(x), int32(y)}, point{}, size{int32(w), int32(h)}
	blend := [4]byte{0, 0, 255, 1} // as the picture's alpha says
	const byAlpha = 2
	r, _, err := updateLayered.Call(s.h, 0, ptr(&at), ptr(&sz), s.bmp.dc, ptr(&zero), 0, ptr(&blend), byAlpha)
	const showOnly = 8
	showWindow.Call(s.h, showOnly)
	return failed("UpdateLayeredWindow", r, err)
}

const (
	margin      = 14
	passThrough = exTransparent | exNoActivate
)

// put shows, moves or removes one sheet.
func (o *overlay) put(s **sheet, monitor string, ex uintptr, img *image.RGBA, where func(m screenAt, w, h int) (x, y int)) error {
	return o.do(func() error {
		o.mu.Lock()
		now := *s
		o.mu.Unlock()
		set := func(x *sheet) { o.mu.Lock(); *s = x; o.mu.Unlock() }
		if img == nil {
			set(nil)
			now.remove()
			return nil
		}
		m, err := find(monitor)
		if err != nil {
			return err
		}
		if now == nil {
			if now, err = sheetWith(ex); err != nil {
				return err
			}
			set(now)
		}
		k := m.scale()
		x, y := where(m, int(float64(img.Rect.Dx())*k+0.5), int(float64(img.Rect.Dy())*k+0.5))
		return now.show(img, x, y, k)
	})
}

func corner(right, down int, low bool) func(screenAt, int, int) (int, int) {
	return func(m screenAt, w, h int) (int, int) {
		x, d := m.work.Max.X-w-int(float64(right)*m.scale()), int(float64(down)*m.scale())
		if low {
			return x, m.work.Max.Y - h - d
		}
		return x, m.work.Min.Y + d
	}
}

func (o *overlay) Panel(monitor string, img *image.RGBA, low bool) error {
	return o.put(&o.panel, monitor, passThrough, img, corner(margin, margin, low))
}

func (o *overlay) Button(b ui.Button, monitor string, img *image.RGBA, right, down int, low bool) error {
	return o.put(&o.buttons[b], monitor, exNoActivate, img, corner(margin+right, margin+down, low))
}

func (o *overlay) Pointer(monitor string, img *image.RGBA, x, y float64) error {
	return o.put(&o.arrow, monitor, passThrough, img, func(m screenAt, _, _ int) (int, int) {
		tip := ui.Tip * m.scale()
		return m.at.Min.X + int(x*float64(m.at.Dx())-tip), m.at.Min.Y + int(y*float64(m.at.Dy())-tip)
	})
}

func (o *overlay) Edge(monitor string, side ui.Side, img *image.RGBA) error {
	return o.put(&o.edges[side], monitor, passThrough, img, func(m screenAt, w, h int) (int, int) {
		x, y := m.at.Min.X, m.at.Min.Y
		switch side {
		case ui.Bottom:
			y = m.at.Max.Y - h
		case ui.Left:
			y += int(ui.GlowWidth * m.scale())
		case ui.Right:
			x, y = m.at.Max.X-w, y+int(ui.GlowWidth*m.scale())
		}
		return x, y
	})
}

func (o *overlay) Size(monitor string) (int, int) {
	m, err := find(monitor)
	if err != nil {
		return 0, 0
	}
	return units(m)
}

func (o *overlay) Clicked(f func(ui.Button)) {
	o.mu.Lock()
	o.clicked = f
	o.mu.Unlock()
}

// Keyboard makes the panel an ordinary window for as long as it is typed into.
func (o *overlay) Keyboard(typed func(ui.Stroke)) error {
	o.mu.Lock()
	panel, before := o.panel, o.before
	o.typed, o.half = typed, 0
	o.mu.Unlock()
	if typed == nil {
		if panel != nil {
			o.do(func() error {
				setLong.Call(panel.h, gwlExStyle, passThrough|exLayered|exTopmost|exToolWindow)
				return nil
			})
		}
		if before != 0 && yes(isWindow, before) {
			return front(before)
		}
		return nil
	}
	if panel == nil {
		return errors.New("there is no panel")
	}
	if h, _, _ := foreground.Call(); h != 0 && pid(h) != win.GetCurrentProcessId() {
		o.mu.Lock()
		o.before = h
		o.mu.Unlock()
	}
	o.do(func() error { setLong.Call(panel.h, gwlExStyle, exLayered|exTopmost|exToolWindow); return nil })
	return front(panel.h)
}

func (*overlay) Clipboard() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := openClipboard.Call(0); r == 0 {
		return ""
	}
	defer closeClipboard.Call()
	const unicodeText = 13
	h, _, _ := clipboardData.Call(unicodeText)
	if h == 0 {
		return ""
	}
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer globalUnlock.Call(h)
	return win.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&p)))
}

// Look takes the system's font and accent colour.
func (*overlay) Look() (k ui.Look) {
	fonts := filepath.Join(os.Getenv("WINDIR"), "Fonts")
	k.Font, k.Bold = filepath.Join(fonts, "segoeui.ttf"), filepath.Join(fonts, "segoeuib.ttf")
	if r, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\DWM`, registry.QUERY_VALUE); err == nil {
		defer r.Close()
		if v, _, err := r.GetIntegerValue("ColorizationColor"); err == nil {
			k.Accent = hex(uint32(v))
		}
	}
	return k
}
