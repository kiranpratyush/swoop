package voice

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Sound goes through winmm, the oldest and plainest of Windows' ways, which converts to
// any format and follows the default device.
var (
	winmm     = windows.NewLazySystemDLL("winmm.dll")
	inCount   = winmm.NewProc("waveInGetNumDevs")
	inCaps    = winmm.NewProc("waveInGetDevCapsW")
	inOpen    = winmm.NewProc("waveInOpen")
	inPrepare = winmm.NewProc("waveInPrepareHeader")
	inAdd     = winmm.NewProc("waveInAddBuffer")
	inStart   = winmm.NewProc("waveInStart")
	inReset   = winmm.NewProc("waveInReset")
	inFree    = winmm.NewProc("waveInUnprepareHeader")
	inClose   = winmm.NewProc("waveInClose")

	outOpen    = winmm.NewProc("waveOutOpen")
	outPrepare = winmm.NewProc("waveOutPrepareHeader")
	outWrite   = winmm.NewProc("waveOutWrite")
	outReset   = winmm.NewProc("waveOutReset")
	outFree    = winmm.NewProc("waveOutUnprepareHeader")
	outClose   = winmm.NewProc("waveOutClose")
)

type waveFormat struct {
	tag, channels      uint16
	rate, bytesPerSec  uint32
	align, bits, extra uint16
}

type waveHeader struct {
	data          uintptr
	size, used    uint32
	user          uintptr
	flags, loops  uint32
	next, reserve uintptr
}

func mono(hz int) *waveFormat {
	return &waveFormat{tag: 1, channels: 1, rate: uint32(hz), bytesPerSec: uint32(hz * 2), align: 2, bits: 16}
}

func wave(what string, r uintptr) error {
	if r == 0 {
		return nil
	}
	return fmt.Errorf("%s: sound error %d", what, r)
}

// Mics lists inputs by number, the user's default first.
func Mics() ([]Mic, error) {
	n, _, _ := inCount.Call()
	var out []Mic
	for i := range n {
		var c struct {
			maker, product  uint16
			version         uint32
			name            [32]uint16
			formats         uint32
			channels, spare uint16
		}
		if r, _, _ := inCaps.Call(i, uintptr(unsafe.Pointer(&c)), unsafe.Sizeof(c)); r == 0 {
			out = append(out, Mic{Name: strconv.Itoa(int(i)), Label: windows.UTF16ToString(c.name[:])})
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no microphone")
	}
	return out, nil
}

const (
	callbackEvent = 0x50000
	headerDone    = 1
	mapper        = ^uintptr(0) >> 32 // WAVE_MAPPER: whatever is the default
	pieces        = 12
	pieceBytes    = rate / 50 * 2 // 20ms
)

type recording struct {
	h     uintptr
	ready windows.Handle
	mem   windows.Handle
	heads *[pieces]waveHeader
	sound *[pieces][pieceBytes]byte
	next  int
	rest  []byte

	mu     sync.Mutex
	closed bool
}

// buffers must not move while Windows writes to them, so they are not Go's.
func outside(size uintptr) (unsafe.Pointer, windows.Handle, error) {
	p, err := windows.LocalAlloc(windows.LPTR, uint32(size))
	if err != nil {
		return nil, 0, err
	}
	return *(*unsafe.Pointer)(unsafe.Pointer(&p)), windows.Handle(p), nil
}

func record(source string) (io.ReadCloser, error) {
	device := uintptr(mapper)
	if source != "" {
		n, err := strconv.Atoi(source)
		if err != nil {
			return nil, fmt.Errorf("no microphone %q", source)
		}
		device = uintptr(n)
	}
	ready, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return nil, err
	}
	m := &recording{ready: ready}
	if r, _, _ := inOpen.Call(uintptr(unsafe.Pointer(&m.h)), device, uintptr(unsafe.Pointer(mono(rate))), uintptr(ready), 0, callbackEvent); r != 0 {
		windows.CloseHandle(ready)
		return nil, wave("microphone", r)
	}
	p, mem, err := outside(unsafe.Sizeof(*m.heads) + unsafe.Sizeof(*m.sound))
	if err != nil {
		inClose.Call(m.h)
		return nil, err
	}
	m.mem = mem
	m.heads = (*[pieces]waveHeader)(p)
	m.sound = (*[pieces][pieceBytes]byte)(unsafe.Add(p, unsafe.Sizeof(*m.heads)))
	for i := range m.heads {
		m.heads[i].data, m.heads[i].size = uintptr(unsafe.Pointer(&m.sound[i])), pieceBytes
		inPrepare.Call(m.h, uintptr(unsafe.Pointer(&m.heads[i])), unsafe.Sizeof(waveHeader{}))
		inAdd.Call(m.h, uintptr(unsafe.Pointer(&m.heads[i])), unsafe.Sizeof(waveHeader{}))
	}
	r, _, _ := inStart.Call(m.h)
	if err := wave("microphone", r); err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}

func (m *recording) Read(b []byte) (int, error) {
	for len(m.rest) == 0 {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return 0, io.EOF
		}
		if h := &m.heads[m.next]; h.flags&headerDone != 0 {
			m.rest = append([]byte(nil), m.sound[m.next][:h.used]...)
			h.flags &^= headerDone
			h.used = 0
			r, _, _ := inAdd.Call(m.h, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(*h))
			m.next = (m.next + 1) % pieces
			m.mu.Unlock()
			if err := wave("microphone", r); err != nil {
				return 0, err // unplugged
			}
			continue
		}
		m.mu.Unlock()
		windows.WaitForSingleObject(m.ready, 200)
	}
	n := copy(b, m.rest)
	m.rest = m.rest[n:]
	return n, nil
}

func (m *recording) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	inReset.Call(m.h)
	for i := range m.heads {
		inFree.Call(m.h, uintptr(unsafe.Pointer(&m.heads[i])), unsafe.Sizeof(waveHeader{}))
	}
	inClose.Call(m.h)
	windows.LocalFree(m.mem)
	return nil // the event stays, for a Read that may still wait on it
}

// play plays s16le mono until it is over or stop is closed.
func play(pcm []byte, hz int, stop <-chan struct{}) error {
	if len(pcm) == 0 {
		return nil
	}
	var h uintptr
	if r, _, _ := outOpen.Call(uintptr(unsafe.Pointer(&h)), mapper, uintptr(unsafe.Pointer(mono(hz))), 0, 0, 0); r != 0 {
		return wave("speaker", r)
	}
	defer outClose.Call(h)
	size := unsafe.Sizeof(waveHeader{})
	p, mem, err := outside(size + uintptr(len(pcm)))
	if err != nil {
		return err
	}
	defer windows.LocalFree(mem)
	head, sound := (*waveHeader)(p), unsafe.Add(p, size)
	copy(unsafe.Slice((*byte)(sound), len(pcm)), pcm)
	head.data, head.size = uintptr(sound), uint32(len(pcm))
	outPrepare.Call(h, uintptr(p), size)
	defer outFree.Call(h, uintptr(p), size)
	defer outReset.Call(h)
	if r, _, _ := outWrite.Call(h, uintptr(p), size); r != 0 {
		return wave("speaker", r)
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for head.flags&headerDone == 0 {
		select {
		case <-stop:
			return nil
		case <-tick.C:
		}
	}
	return nil
}
