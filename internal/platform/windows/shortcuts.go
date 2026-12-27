//go:build windows

package windows

import (
	"errors"
	"runtime"

	win "golang.org/x/sys/windows"

	"swoop/internal/keys"
	"swoop/internal/platform"
)

var (
	registerHotKey   = entry(user32, "RegisterHotKey")
	unregisterHotKey = entry(user32, "UnregisterHotKey")
)

// Shortcuts are hot keys of a thread that only waits for them.
func (*Windows) Shortcuts(ss []platform.Shortcut, pressed func(string)) (map[string]error, func()) {
	const (
		wmHotKey = 0x312
		quit     = 0x12
		alt      = 1
		ctrl     = 2
		shift    = 4
		super    = 8
		noRepeat = 0x4000
	)
	failed := map[string]error{}
	ready, done := make(chan uint32), make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)
		var m message
		peekMessage.Call(ptr(&m), 0, 0, 0, 0) // makes the queue
		for i, s := range ss {
			vk, ok := virtual[s.Keys.Code]
			if !ok {
				failed[s.Word] = platform.ErrUnsupported
				continue
			}
			mods := uintptr(noRepeat)
			for _, x := range []struct {
				bit uint32
				is  uintptr
			}{{keys.Alt, alt}, {keys.Ctrl, ctrl}, {keys.Shift, shift}, {keys.Super, super}} {
				if s.Keys.Mods&x.bit != 0 {
					mods |= x.is
				}
			}
			if r, _, _ := registerHotKey.Call(0, uintptr(i+1), mods, uintptr(vk)); r == 0 {
				failed[s.Word] = errors.New("taken by another program")
				continue
			}
			defer unregisterHotKey.Call(0, uintptr(i+1))
		}
		ready <- win.GetCurrentThreadId()
		for {
			if r, _, _ := getMessage.Call(ptr(&m), 0, 0, 0); int32(r) <= 0 {
				return
			}
			if n := int(m.wparam); m.id == wmHotKey && n >= 1 && n <= len(ss) {
				pressed(ss[n-1].Word)
			}
		}
	}()
	thread := <-ready
	return failed, func() {
		postThread.Call(uintptr(thread), quit, 0, 0)
		<-done
	}
}
