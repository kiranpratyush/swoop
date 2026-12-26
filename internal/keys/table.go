package keys

// Key is where a character is on a US keyboard.
type Key struct {
	Code  uint32
	Shift bool
}

// US maps characters to evdev keycodes on a US layout.
var US = map[rune]Key{' ': {57, false}, '\n': {28, false}, '\t': {15, false}}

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
			US[rune(r.plain[i])] = Key{r.first + uint32(i), false}
			US[rune(r.shift[i])] = Key{r.first + uint32(i), true}
		}
	}
}

var modNames = map[string]uint32{
	"shift": Shift, "shift_l": Shift, "shift_r": Shift,
	"ctrl": Ctrl, "control": Ctrl, "control_l": Ctrl, "control_r": Ctrl,
	"alt": Alt, "alt_l": Alt, "alt_r": Alt, "option": Alt,
	"super": Super, "super_l": Super, "super_r": Super, "meta": Super, "cmd": Super, "win": Super,
}

var modCodes = map[uint32]uint32{Shift: 42, Ctrl: 29, Alt: 56, Super: 125}

var keyNames = map[string]uint32{
	"return": 28, "enter": 28, "kp_enter": 96, "tab": 15, "escape": 1, "esc": 1, "space": 57,
	"backspace": 14, "delete": 111, "del": 111, "insert": 110,
	"up": 103, "down": 108, "left": 105, "right": 106, "arrowup": 103, "arrowdown": 108, "arrowleft": 105, "arrowright": 106,
	"home": 102, "end": 107, "page_up": 104, "pageup": 104, "prior": 104, "page_down": 109, "pagedown": 109, "next": 109,
	"f1": 59, "f2": 60, "f3": 61, "f4": 62, "f5": 63, "f6": 64, "f7": 65, "f8": 66, "f9": 67, "f10": 68, "f11": 87, "f12": 88,
	"caps_lock": 58, "print": 99, "menu": 127, "pause": 119,
	"minus": 12, "equal": 13, "plus": 78, "comma": 51, "period": 52, "slash": 53, "backslash": 43,
	"semicolon": 39, "apostrophe": 40, "grave": 41, "bracketleft": 26, "bracketright": 27,
}
