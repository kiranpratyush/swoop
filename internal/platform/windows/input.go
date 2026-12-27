//go:build windows

package windows

import (
	"context"
	"fmt"
	"time"
	"unicode/utf16"
	"unsafe"

	"swoop/internal/keys"
)

// input is INPUT with a MOUSEINPUT or KEYBDINPUT in it, as 64-bit Windows lays it out.
type input struct {
	kind uint32
	_    uint32
	data [32]byte
}

type mouseInput struct {
	dx, dy      int32
	data, flags uint32
	time        uint32
	extra       uintptr
}

type keyInput struct {
	vk, scan uint16
	flags    uint32
	time     uint32
	extra    uintptr
}

func mouse(m mouseInput) (in input) { *(*mouseInput)(unsafe.Pointer(&in.data)) = m; return in }
func keyboard(k keyInput) (in input) {
	in.kind = 1
	*(*keyInput)(unsafe.Pointer(&in.data)) = k
	return in
}

func send(in ...input) error {
	if len(in) == 0 {
		return nil
	}
	n, _, err := sendInput.Call(uintptr(len(in)), ptr(&in[0]), unsafe.Sizeof(in[0]))
	if int(n) != len(in) {
		return fmt.Errorf("Windows refused the input (the window in front may run as administrator, or the screen is locked): %w", err)
	}
	return nil
}

const (
	keyShift, keyCtrl, keyAlt, keyWin = 0xA0, 0xA2, 0xA4, 0x5B

	flagExtended = 1
	flagUp       = 2
	flagUnicode  = 4
)

// virtual maps key numbers (evdev) to virtual keys. They are named by what is printed on a
// US keyboard, so shortcuts mean the same on every layout.
var virtual = map[uint32]uint16{
	1: 0x1B, 12: 0xBD, 13: 0xBB, 14: 8, 15: 9, 26: 0xDB, 27: 0xDD, 28: 13, 29: keyCtrl, 39: 0xBA, 40: 0xDE, 41: 0xC0, 42: keyShift, 43: 0xDC,
	51: 0xBC, 52: 0xBE, 53: 0xBF, 54: 0xA1, 56: keyAlt, 57: 0x20, 58: 0x14, 78: 0x6B, 87: 0x7A, 88: 0x7B, 96: 13, 97: 0xA3, 99: 0x2C, 100: 0xA5,
	102: 0x24, 103: 0x26, 104: 0x21, 105: 0x25, 106: 0x27, 107: 0x23, 108: 0x28, 109: 0x22, 110: 0x2D, 111: 0x2E, 119: 0x13, 125: keyWin, 127: 0x5D,
}

func init() {
	for first, row := range map[uint32]string{2: "1234567890", 16: "QWERTYUIOP", 30: "ASDFGHJKL", 44: "ZXCVBNM"} {
		for i := range row {
			virtual[first+uint32(i)] = uint16(row[i])
		}
	}
	for i := range uint16(10) {
		virtual[59+uint32(i)] = 0x70 + i // F1 to F10
	}
}

var extended = map[uint16]bool{0x21: true, 0x22: true, 0x23: true, 0x24: true, 0x25: true, 0x26: true, 0x27: true, 0x28: true, 0x2C: true, 0x2D: true, 0x2E: true, 0x5B: true, 0x5D: true, 0xA3: true, 0xA5: true}

func stroke(vk uint16, down bool) input {
	scan, _, _ := mapKey.Call(uintptr(vk), 0)
	k := keyInput{vk: vk, scan: uint16(scan)}
	if extended[vk] {
		k.flags |= flagExtended
	}
	if !down {
		k.flags |= flagUp
	}
	return keyboard(k)
}

func press(vk uint16, down bool) error { return send(stroke(vk, down)) }

// device is the user's mouse and keyboard.
type device struct {
	at   screenAt
	held uint32
}

func (d *device) Move(x, y, w, h int) error {
	px := d.at.at.Min.X + (2*x+1)*d.at.at.Dx()/(2*w)
	py := d.at.at.Min.Y + (2*y+1)*d.at.at.Dy()/(2*h)
	metric := func(i uintptr) int { n, _, _ := metrics.Call(i); return int(int32(n)) }
	left, top, across, down := metric(76), metric(77), metric(78), metric(79) // of all monitors together
	const move, everywhere, absolute = 1, 0x4000, 0x8000
	err := send(mouse(mouseInput{dx: int32(((px-left)*65536 + 32768) / max(1, across)), dy: int32(((py-top)*65536 + 32768) / max(1, down)), flags: move | everywhere | absolute}))
	if err != nil {
		return err
	}
	var p point
	if getCursor.Call(ptr(&p)); int(p.X) != px || int(p.Y) != py { // rounding
		setCursor.Call(uintptr(px), uintptr(py))
	}
	return nil
}

func (d *device) Button(b uint32, down bool) error {
	flag := map[uint32]uint32{keys.Left: 2, keys.Right: 8, keys.Middle: 0x20}[b]
	if flag == 0 {
		return fmt.Errorf("no mouse button %d", b)
	}
	if !down {
		flag <<= 1
	}
	return send(mouse(mouseInput{flags: flag}))
}

func (d *device) Wheel(step int, horizontal bool) error {
	const notch, wheel, across = 120, 0x800, 0x1000
	if horizontal {
		return send(mouse(mouseInput{data: uint32(int32(step * notch)), flags: across}))
	}
	return send(mouse(mouseInput{data: uint32(int32(-step * notch)), flags: wheel}))
}

func (d *device) Hold(mods uint32) error {
	var in []input
	for _, m := range []struct {
		bit uint32
		vk  uint16
	}{{keys.Super, keyWin}, {keys.Ctrl, keyCtrl}, {keys.Alt, keyAlt}, {keys.Shift, keyShift}} {
		if (d.held^mods)&m.bit != 0 {
			in = append(in, stroke(m.vk, mods&m.bit != 0))
		}
	}
	d.held = mods
	return send(in...)
}

func (d *device) Key(code uint32, down bool) error {
	vk, ok := virtual[code]
	if !ok {
		return fmt.Errorf("no key %d", code)
	}
	in := stroke(vk, down)
	if code == 96 { // Return on the number pad
		(*keyInput)(unsafe.Pointer(&in.data)).flags |= flagExtended
	}
	return send(in)
}

// perCharacter is the pause after each one. Windows 11's Notepad, and others with the same
// text box, turn characters that follow faster into repeats of the last ("....."): with 1 ms
// not one of 40 texts arrived whole, with 5 ms some did not, and with 12 ms all did. Whiteboards and the like on
// web pages have more to do for each, so it is rather more than that.
const perCharacter = 20 * time.Millisecond

// Type sends characters as such, whatever the keyboard layout.
func (d *device) Type(ctx context.Context, text string) error {
	for _, r := range text {
		if err := ctx.Err(); err != nil {
			return err
		}
		var in []input
		switch r {
		case '\r':
			continue
		case '\n':
			in = []input{stroke(13, true), stroke(13, false)}
		case '\t':
			in = []input{stroke(9, true), stroke(9, false)}
		default:
			for _, u := range utf16.Encode([]rune{r}) {
				in = append(in, keyboard(keyInput{scan: u, flags: flagUnicode}), keyboard(keyInput{scan: u, flags: flagUnicode | flagUp}))
			}
		}
		if err := send(in...); err != nil {
			return err
		}
		time.Sleep(perCharacter)
	}
	return nil
}

func (d *device) Sync() {}
