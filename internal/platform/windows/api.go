//go:build windows

package windows

import (
	"fmt"
	"syscall"
	"unsafe"

	win "golang.org/x/sys/windows"
)

var (
	user32  = win.NewLazySystemDLL("user32.dll")
	gdi32   = win.NewLazySystemDLL("gdi32.dll")
	kernel  = win.NewLazySystemDLL("kernel32.dll")
	dwmapi  = win.NewLazySystemDLL("dwmapi.dll")
	ole32   = win.NewLazySystemDLL("ole32.dll")
	shcore  = win.NewLazySystemDLL("shcore.dll")
	entry   = func(d *win.LazyDLL, n string) *win.LazyProc { return d.NewProc(n) }
	enumMon = entry(user32, "EnumDisplayMonitors")
	monInfo = entry(user32, "GetMonitorInfoW")
	monFrom = entry(user32, "MonitorFromWindow")
	monDPI  = entry(shcore, "GetDpiForMonitor")
	setDPI  = entry(user32, "SetProcessDpiAwarenessContext")
	metrics = entry(user32, "GetSystemMetrics")

	enumWindows  = entry(user32, "EnumWindows")
	windowText   = entry(user32, "GetWindowTextW")
	windowRect   = entry(user32, "GetWindowRect")
	windowLong   = entry(user32, "GetWindowLongPtrW")
	setLong      = entry(user32, "SetWindowLongPtrW")
	windowOwner  = entry(user32, "GetWindow")
	isIconic     = entry(user32, "IsIconic")
	isZoomed     = entry(user32, "IsZoomed")
	isVisible    = entry(user32, "IsWindowVisible")
	isWindow     = entry(user32, "IsWindow")
	foreground   = entry(user32, "GetForegroundWindow")
	setFore      = entry(user32, "SetForegroundWindow")
	showWindow   = entry(user32, "ShowWindow")
	setPos       = entry(user32, "SetWindowPos")
	postMessage  = entry(user32, "PostMessageW")
	dwmAttribute = entry(dwmapi, "DwmGetWindowAttribute")

	getCursor = entry(user32, "GetCursorPos")
	setCursor = entry(user32, "SetCursorPos")
	sendInput = entry(user32, "SendInput")
	lastInput = entry(user32, "GetLastInputInfo")
	tickCount = entry(kernel, "GetTickCount")
	mapKey    = entry(user32, "MapVirtualKeyW")

	createDC      = entry(gdi32, "CreateDCW")
	compatibleDC  = entry(gdi32, "CreateCompatibleDC")
	dibSection    = entry(gdi32, "CreateDIBSection")
	selectObject  = entry(gdi32, "SelectObject")
	deleteObject  = entry(gdi32, "DeleteObject")
	deleteDC      = entry(gdi32, "DeleteDC")
	bitBlt        = entry(gdi32, "BitBlt")
	gdiFlush      = entry(gdi32, "GdiFlush")
	registerClass = entry(user32, "RegisterClassExW")
	createWindow  = entry(user32, "CreateWindowExW")
	destroyWindow = entry(user32, "DestroyWindow")
	defWindow     = entry(user32, "DefWindowProcW")
	getMessage    = entry(user32, "GetMessageW")
	translate     = entry(user32, "TranslateMessage")
	dispatch      = entry(user32, "DispatchMessageW")
	postThread    = entry(user32, "PostThreadMessageW")
	peekMessage   = entry(user32, "PeekMessageW")
	updateLayered = entry(user32, "UpdateLayeredWindow")
	setAffinity   = entry(user32, "SetWindowDisplayAffinity")
	loadCursor    = entry(user32, "LoadCursorW")
	useCursor     = entry(user32, "SetCursor")
	keyState      = entry(user32, "GetKeyState")

	openClipboard  = entry(user32, "OpenClipboard")
	closeClipboard = entry(user32, "CloseClipboard")
	clipboardData  = entry(user32, "GetClipboardData")
	setClipboard   = entry(user32, "SetClipboardData")
	emptyClipboard = entry(user32, "EmptyClipboard")
	nextFormat     = entry(user32, "EnumClipboardFormats")
	registerFormat = entry(user32, "RegisterClipboardFormatW")
	clipboardCount = entry(user32, "GetClipboardSequenceNumber")
	globalAlloc    = entry(kernel, "GlobalAlloc")
	globalFree     = entry(kernel, "GlobalFree")
	globalSize     = entry(kernel, "GlobalSize")
	globalLock     = entry(kernel, "GlobalLock")
	globalUnlock   = entry(kernel, "GlobalUnlock")
	powerStatus    = entry(kernel, "GetSystemPowerStatus")
	createInstance = entry(ole32, "CoCreateInstance")
)

type point struct{ X, Y int32 }
type rect struct{ Left, Top, Right, Bottom int32 }
type size struct{ W, H int32 }

type monitorInfo struct {
	Size          uint32
	Monitor, Work rect
	Flags         uint32
	Device        [32]uint16
}

type bitmapInfo struct {
	Size                   uint32
	Width, Height          int32
	Planes, Bits           uint16
	Compression, ImageSize uint32
	XPels, YPels           int32
	Used, Important        uint32
	_                      uint32 // room for one colour
}

// failed makes an error of a call that reports failure as zero.
func failed(what string, r uintptr, err error) error {
	if r != 0 {
		return nil
	}
	if e, ok := err.(syscall.Errno); ok && e == 0 {
		return fmt.Errorf("%s failed", what)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func ptr[T any](p *T) uintptr { return uintptr(unsafe.Pointer(p)) }
func wide(s string) *uint16   { p, _ := win.UTF16PtrFromString(s); return p }

// bitmap is memory that GDI can draw on: 32 bits a pixel, blue first, top row first.
type bitmap struct {
	dc, bmp uintptr
	pix     []byte
	w, h    int
}

func newBitmap(w, h int) (*bitmap, error) {
	b := &bitmap{w: w, h: h}
	dc, _, err := compatibleDC.Call(0)
	if err := failed("CreateCompatibleDC", dc, err); err != nil {
		return nil, err
	}
	b.dc = dc
	info := bitmapInfo{Size: 40, Width: int32(w), Height: int32(-h), Planes: 1, Bits: 32}
	var bits unsafe.Pointer
	b.bmp, _, err = dibSection.Call(dc, ptr(&info), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if err := failed("CreateDIBSection", b.bmp, err); err != nil {
		deleteDC.Call(dc)
		return nil, err
	}
	selectObject.Call(dc, b.bmp)
	b.pix = unsafe.Slice((*byte)(bits), w*h*4)
	return b, nil
}

func (b *bitmap) free() {
	if b != nil {
		deleteDC.Call(b.dc)
		deleteObject.Call(b.bmp)
	}
}
