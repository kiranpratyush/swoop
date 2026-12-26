package input

type usKey struct {
	code  uint32
	shift bool
}

// usKeys maps characters to evdev keycodes on a US layout.
var usKeys = map[rune]usKey{' ': {57, false}, '\n': {28, false}, '\t': {15, false}}

func init() {
	rows := []struct {
		first        uint32
		plain, shift string
	}{
		{2, "1234567890-=", "!@#$%^&*()_+"},
		{16, "qwertyuiop[]", "QWERTYUIOP{}"},
		{30, "asdfghjkl;'`", "ASDFGHJKL:\"~"},
		{43, "\\zxcvbnm,./", "|ZXCVBNM<>?"},
	}
	for _, r := range rows {
		for i := range r.plain {
			usKeys[rune(r.plain[i])] = usKey{r.first + uint32(i), false}
			usKeys[rune(r.shift[i])] = usKey{r.first + uint32(i), true}
		}
	}
}

var modNames = map[string]uint32{
	"shift": modShift, "shift_l": modShift, "shift_r": modShift,
	"ctrl": modCtrl, "control": modCtrl, "control_l": modCtrl, "control_r": modCtrl,
	"alt": modAlt, "alt_l": modAlt, "alt_r": modAlt, "option": modAlt,
	"super": modSuper, "super_l": modSuper, "super_r": modSuper, "meta": modSuper, "cmd": modSuper, "win": modSuper,
}

var modCodes = map[uint32]uint32{modShift: 42, modCtrl: 29, modAlt: 56, modSuper: 125}

var keyNames = map[string]uint32{
	"return": 28, "enter": 28, "kp_enter": 96, "tab": 15, "escape": 1, "esc": 1, "space": 57,
	"backspace": 14, "delete": 111, "del": 111, "insert": 110,
	"up": 103, "down": 108, "left": 105, "right": 106,
	"home": 102, "end": 107, "page_up": 104, "pageup": 104, "prior": 104, "page_down": 109, "pagedown": 109, "next": 109,
	"f1": 59, "f2": 60, "f3": 61, "f4": 62, "f5": 63, "f6": 64, "f7": 65, "f8": 66, "f9": 67, "f10": 68, "f11": 87, "f12": 88,
	"caps_lock": 58, "print": 99, "menu": 127, "pause": 119,
	"minus": 12, "equal": 13, "plus": 78, "comma": 51, "period": 52, "slash": 53, "backslash": 43,
	"semicolon": 39, "apostrophe": 40, "grave": 41, "bracketleft": 26, "bracketright": 27,
}
