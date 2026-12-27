//go:build windows

// Package windows runs swoop on Windows 10 and 11, through the system's own libraries.
package windows

import (
	"context"
	"errors"
	"fmt"
	"image"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	win "golang.org/x/sys/windows"

	"swoop/internal/keys"
	"swoop/internal/platform"
	"swoop/internal/tool"
	"swoop/internal/ui"
)

type Windows struct {
	programs func() []platform.Program
}

var _ platform.Platform = (*Windows)(nil)

func Open() (platform.Platform, error) {
	const perMonitorV2 = ^uintptr(3) // -4: every coordinate is a real pixel
	setDPI.Call(perMonitorV2)
	w := &Windows{programs: sync.OnceValue(installed)}
	go w.programs() // takes a second
	return w, nil
}

func (*Windows) Close()                    {}
func (*Windows) About() string             { return "Windows desktop" }
func (*Windows) Panel() (ui.Screen, error) { return newPanel() }

// screenAt is one monitor.
type screenAt struct {
	handle     uintptr
	name       string
	at, work   image.Rectangle
	primary    bool
	dotsPerInc uint32
}

func (s screenAt) scale() float64 { return max(1, float64(s.dotsPerInc)/96) }

func area(r rect) image.Rectangle {
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

// Callbacks can never be given back, so there is one of each, and one user at a time.
var (
	listing   sync.Mutex
	handles   []uintptr
	noteFirst = win.NewCallback(func(h, _, _, _ uintptr) uintptr { handles = append(handles, h); return 1 })
	noteTwo   = win.NewCallback(func(h, _ uintptr) uintptr { handles = append(handles, h); return 1 })
)

func collect(f func()) []uintptr {
	listing.Lock()
	defer listing.Unlock()
	handles = nil
	f()
	return handles
}

func describe(h uintptr) screenAt {
	i := monitorInfo{}
	i.Size = uint32(unsafe.Sizeof(i))
	monInfo.Call(h, ptr(&i))
	s := screenAt{handle: h, name: strings.TrimPrefix(win.UTF16ToString(i.Device[:]), `\\.\`), at: area(i.Monitor), work: area(i.Work), primary: i.Flags&1 != 0, dotsPerInc: 96}
	var x, y uint32
	if r, _, _ := monDPI.Call(h, 0, ptr(&x), ptr(&y)); r == 0 && x > 0 {
		s.dotsPerInc = x
	}
	return s
}

func screens() []screenAt {
	var out []screenAt
	for _, h := range collect(func() { enumMon.Call(0, 0, noteFirst, 0) }) {
		out = append(out, describe(h))
	}
	return out
}

// find is a monitor by name; an empty name is the primary one.
func find(name string) (screenAt, error) {
	var have []string
	for _, s := range screens() {
		if s.name == name || name == "" && s.primary {
			return s, nil
		}
		have = append(have, s.name)
	}
	return screenAt{}, fmt.Errorf("no monitor %q (have %s)", name, strings.Join(have, ", "))
}

func of(window uintptr) screenAt {
	const nearest = 2
	h, _, _ := monFrom.Call(window, nearest)
	return describe(h)
}

func (*Windows) Monitors() []platform.Monitor {
	fore, _, _ := foreground.Call()
	front := of(fore)
	var out []platform.Monitor
	for _, s := range screens() {
		out = append(out, platform.Monitor{Name: s.name, At: s.at, Focused: s.handle == front.handle || fore == 0 && s.primary})
	}
	return out
}

const (
	gwlStyle, gwlExStyle = ^uintptr(15), ^uintptr(19) // -16, -20
	exTransparent        = 0x20
	exToolWindow         = 0x80
	exAppWindow          = 0x40000
	exLayered            = 0x80000
	exNoActivate         = 0x8000000
	exTopmost            = 0x8
)

func title(h uintptr) string {
	var b [512]uint16
	windowText.Call(h, ptr(&b[0]), uintptr(len(b)))
	return win.UTF16ToString(b[:])
}

func yes(p *win.LazyProc, h uintptr) bool { r, _, _ := p.Call(h); return r != 0 }

func pid(h uintptr) uint32 {
	var id uint32
	win.GetWindowThreadProcessId(win.HWND(h), &id)
	return id
}

// program is the name of a window's program file: "code", "chrome".
func program(h uintptr) string {
	p, err := win.OpenProcess(win.PROCESS_QUERY_LIMITED_INFORMATION, false, pid(h))
	if err != nil {
		return ""
	}
	defer win.CloseHandle(p)
	var b [1024]uint16
	n := uint32(len(b))
	if win.QueryFullProcessImageName(p, 0, &b[0], &n) != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(filepath.Base(win.UTF16ToString(b[:n]))), ".exe")
}

// ordinary reports whether a window is one that the taskbar would show.
func ordinary(h uintptr) bool {
	if !yes(isVisible, h) || pid(h) == win.GetCurrentProcessId() {
		return false
	}
	ex, _, _ := windowLong.Call(h, gwlExStyle)
	const owner = 4
	owned, _, _ := windowOwner.Call(h, owner)
	if ex&exAppWindow == 0 && (ex&(exToolWindow|exNoActivate) != 0 || owned != 0) {
		return false
	}
	var cloaked uint32 // on another virtual desktop, or an app that sleeps
	dwmAttribute.Call(h, 14, ptr(&cloaked), 4)
	return cloaked == 0 && title(h) != "" && title(h) != "Program Manager"
}

func bounds(h uintptr) image.Rectangle {
	var r rect // without the invisible border, if possible
	if e, _, _ := dwmAttribute.Call(h, 9, ptr(&r), unsafe.Sizeof(r)); e != 0 {
		windowRect.Call(h, ptr(&r))
	}
	return area(r)
}

// Windows come in the order in which they lie, which is that of their last use.
func (*Windows) Windows() ([]platform.Window, error) {
	fore, _, _ := foreground.Call()
	var out []platform.Window
	for _, h := range collect(func() { enumWindows.Call(noteTwo, 0) }) {
		if !ordinary(h) {
			continue
		}
		on := of(h)
		at := bounds(h)
		w := platform.Window{ID: "0x" + strconv.FormatUint(uint64(h), 16), Class: program(h), PID: int(pid(h)), Title: title(h), Monitor: on.name, At: at,
			Focused: h == fore, Minimized: yes(isIconic, h)}
		w.Full = !w.Minimized && (yes(isZoomed, h) || at == on.at)
		if w.Focused {
			out = append([]platform.Window{w}, out...)
		} else {
			out = append(out, w)
		}
	}
	return out, nil
}

func (*Windows) Cursor() (x, y int, ok bool) {
	var p point
	r, _, _ := getCursor.Call(ptr(&p))
	return int(p.X), int(p.Y), r != 0
}

func (*Windows) MoveCursor(x, y int) { setCursor.Call(uintptr(x), uintptr(y)) }

func (*Windows) Idle() (time.Duration, bool) {
	last := struct{ size, at uint32 }{size: 8}
	if r, _, _ := lastInput.Call(ptr(&last)); r == 0 {
		return 0, false
	}
	now, _, _ := tickCount.Call()
	return time.Duration(uint32(now)-last.at) * time.Millisecond, true // both wrap around alike
}

func handle(id string) (uintptr, error) {
	n, err := strconv.ParseUint(strings.TrimPrefix(id, "0x"), 16, 64)
	if err != nil || !yes(isWindow, uintptr(n)) {
		return 0, fmt.Errorf("no window with id %q", id)
	}
	return uintptr(n), nil
}

const (
	swMaximize = 3
	swMinimize = 6
	swRestore  = 9
)

func (*Windows) Focus(id string) error {
	h, err := handle(id)
	if err != nil {
		return err
	}
	return front(h)
}

// front brings a window forward. Windows lets only the program with the last input do
// that; a tap of Alt makes this one count as such.
func front(h uintptr) error {
	if yes(isIconic, h) {
		showWindow.Call(h, swRestore)
	}
	for try := range 3 {
		if try > 0 {
			press(keyAlt, true)
			press(keyAlt, false)
		}
		setFore.Call(h)
		for range 10 {
			if f, _, _ := foreground.Call(); f == h {
				return nil
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	return errors.New("Windows did not let the window come to the front")
}

func (w *Windows) FocusMonitor(name string) error {
	ws, err := w.Windows()
	if err != nil {
		return err
	}
	for _, x := range ws {
		if x.Monitor == name && !x.Minimized {
			return w.Focus(x.ID)
		}
	}
	return fmt.Errorf("no window is open on %s", name)
}

func (*Windows) Ops() []string {
	return []string{platform.ToMonitor, platform.Resize, platform.Maximize, platform.Restore, platform.Center, platform.Minimize, platform.Close}
}

// place moves a window so that its visible edges are at r.
func place(h uintptr, r image.Rectangle) error {
	var outer rect
	windowRect.Call(h, ptr(&outer))
	o, in := area(outer), bounds(h)
	r.Min = r.Min.Sub(in.Min.Sub(o.Min))
	r.Max = r.Max.Add(o.Max.Sub(in.Max))
	const noOrder, noActivate = 4, 16
	ok, _, e := setPos.Call(h, 0, uintptr(r.Min.X), uintptr(r.Min.Y), uintptr(r.Dx()), uintptr(r.Dy()), noOrder|noActivate)
	return failed("moving the window", ok, e)
}

func (*Windows) Arrange(_ context.Context, w platform.Window, op, to string) error {
	h, err := handle(w.ID)
	if err != nil {
		return err
	}
	full := yes(isZoomed, h)
	calm := func() {
		if full || yes(isIconic, h) {
			showWindow.Call(h, swRestore)
		}
	}
	switch op {
	case platform.ToMonitor:
		s, err := find(to)
		if err != nil || to == "" {
			return fmt.Errorf("no monitor %q", to)
		}
		calm()
		from, at := of(h), bounds(h)
		size := image.Pt(min(at.Dx(), s.work.Dx()), min(at.Dy(), s.work.Dy()))
		corner := s.work.Min.Add(at.Min.Sub(from.work.Min))
		corner.X = max(s.work.Min.X, min(corner.X, s.work.Max.X-size.X))
		corner.Y = max(s.work.Min.Y, min(corner.Y, s.work.Max.Y-size.Y))
		if err := place(h, image.Rectangle{Min: corner, Max: corner.Add(size)}); err != nil {
			return err
		}
		if full {
			showWindow.Call(h, swMaximize)
		}
		return front(h)
	case platform.Resize:
		var x, y int
		if _, err := fmt.Sscanf(to, "%dx%d", &x, &y); err != nil {
			return err
		}
		calm()
		at := bounds(h).Min
		return place(h, image.Rectangle{Min: at, Max: at.Add(image.Pt(x, y))})
	case platform.Center:
		calm()
		work, at := of(h).work, bounds(h)
		corner := work.Min.Add(work.Size().Sub(at.Size()).Div(2))
		return place(h, image.Rectangle{Min: corner, Max: corner.Add(at.Size())})
	case platform.Maximize:
		showWindow.Call(h, swMaximize)
	case platform.Restore:
		showWindow.Call(h, swRestore)
	case platform.Minimize:
		showWindow.Call(h, swMinimize)
	case platform.Close:
		const wmClose = 0x10
		r, _, e := postMessage.Call(h, wmClose, 0, 0)
		return failed("closing the window", r, e)
	default:
		return platform.ErrUnsupported
	}
	return nil
}

// Workspace moves between virtual desktops with the system's own keys; there is no
// official way to go to one by number.
func (*Windows) Workspace(to string) error {
	code := map[string]uint32{"next": 106, "previous": 105, "back": 105}[to]
	if code == 0 {
		return fmt.Errorf("only next and previous: %w", platform.ErrUnsupported)
	}
	d := &device{}
	d.Hold(keys.Ctrl | keys.Super)
	defer d.Hold(0)
	d.Key(code, true)
	return d.Key(code, false)
}

func (w *Windows) Programs() []platform.Program { return w.programs() }

func (*Windows) Tools(func(...string) bool) []tool.Tool { return nil }
