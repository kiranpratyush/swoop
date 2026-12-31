//go:build windows

package windows

import (
	"runtime"
	"time"
	"unsafe"

	win "golang.org/x/sys/windows"
)

const unicodeText = 13

type clip struct {
	format uintptr
	data   []byte
}

func format(name string) uintptr {
	p, _ := win.UTF16PtrFromString(name)
	f, _, _ := registerFormat.Call(ptr(p))
	return f
}

// open waits a little, as only one program at a time can have the clipboard. The caller
// must stay on its thread until close.
func openClip() bool {
	for range 10 {
		if r, _, _ := openClipboard.Call(0); r != 0 {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

func readClip(f uintptr) ([]byte, bool) {
	h, _, _ := clipboardData.Call(f)
	if h == 0 {
		return nil, false
	}
	n, _, _ := globalSize.Call(h)
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		return nil, false
	}
	defer globalUnlock.Call(h)
	return append([]byte(nil), unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), n)...), true
}

func writeClip(c clip) bool {
	const moveable = 2
	h, _, _ := globalAlloc.Call(moveable, uintptr(max(1, len(c.data))))
	if h == 0 {
		return false
	}
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		globalFree.Call(h)
		return false
	}
	copy(unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), len(c.data)), c.data)
	globalUnlock.Call(h)
	if r, _, _ := setClipboard.Call(c.format, h); r == 0 {
		globalFree.Call(h) // otherwise it is the system's now
		return false
	}
	return true
}

// saveClip copies what is on the clipboard. It is not ok if there is something that could not
// be put back as it was, such as a picture, files or cells of a spreadsheet.
func saveClip() (all []clip, ok bool) {
	const most = 4 << 20
	keep := map[uintptr]bool{unicodeText: true, format("HTML Format"): true, format("Rich Text Format"): true}
	for _, f := range private() {
		keep[f] = true
	}
	// Made from the text by the system, or of use only to the browser it came from.
	skip := map[uintptr]bool{1: true, 7: true, 16: true, format("Chromium internal source URL"): true, format("Chromium internal source RFH token"): true}
	for f, _, _ := nextFormat.Call(0); f != 0; f, _, _ = nextFormat.Call(f) {
		if skip[f] {
			continue
		}
		if !keep[f] {
			return nil, false
		}
		b, ok := readClip(f)
		if !ok || len(b) > most {
			return nil, false
		}
		all = append(all, clip{f, b})
	}
	return all, true
}

// private are the marks that keep something out of the clipboard's history and the cloud.
func private() []uintptr {
	return []uintptr{format("ExcludeClipboardContentFromMonitorProcessing"), format("CanIncludeInClipboardHistory"), format("CanUploadToCloudClipboard")}
}

// fill puts these in place of what is there. The clipboard must be open.
func fill(all []clip) bool {
	if r, _, _ := emptyClipboard.Call(); r == 0 {
		return false
	}
	ok, marked := true, map[uintptr]bool{}
	for _, c := range all {
		ok = writeClip(c) && ok
		marked[c.format] = true
	}
	if len(all) > 0 {
		for _, f := range private() {
			if !marked[f] {
				writeClip(clip{f, make([]byte, 4)}) // zero: no
			}
		}
	}
	return ok
}

// Lend puts text on the clipboard, for pasting, until the returned function gives back what
// was there. It is not ok, and nothing has changed, if that could not be given back.
func (d *device) Lend(text string) (giveBack func(), ok bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	u, err := win.UTF16FromString(text)
	if err != nil || !openClip() {
		return nil, false
	}
	old, ok := saveClip()
	if ok && !fill([]clip{{unicodeText, unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), 2*len(u))}}) {
		fill(old)
		ok = false
	}
	closeClipboard.Call()
	if !ok {
		return nil, false
	}
	mine, _, _ := clipboardCount.Call()
	return func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if !openClip() {
			return
		}
		defer closeClipboard.Call()
		if now, _, _ := clipboardCount.Call(); now == mine { // else the user has copied something
			fill(old)
		}
	}, true
}
