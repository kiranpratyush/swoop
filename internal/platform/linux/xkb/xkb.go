//go:build linux

// Package xkb turns key codes into characters by the user's own keyboard layout, with dead
// keys and compose sequences. libxkbcommon does the work: every Wayland desktop has it.
package xkb

/*
#cgo pkg-config: xkbcommon
#include <stdlib.h>
#include <locale.h>
#include <xkbcommon/xkbcommon.h>
#include <xkbcommon/xkbcommon-compose.h>
*/
import "C"

import (
	"errors"
	"os"
	"unsafe"
)

// Layout is one keyboard's layout and the state of its modifiers.
type Layout struct {
	ctx     *C.struct_xkb_context
	keymap  *C.struct_xkb_keymap
	state   *C.struct_xkb_state
	compose *C.struct_xkb_compose_state // nil without a table for the language
}

// New reads a keymap as the compositor sends it.
func New(text []byte) (*Layout, error) {
	l := &Layout{ctx: C.xkb_context_new(C.XKB_CONTEXT_NO_FLAGS)}
	if l.ctx == nil {
		return nil, errors.New("no xkb context")
	}
	s := C.CString(string(text))
	defer C.free(unsafe.Pointer(s))
	if l.keymap = C.xkb_keymap_new_from_string(l.ctx, s, C.XKB_KEYMAP_FORMAT_TEXT_V1, C.XKB_KEYMAP_COMPILE_NO_FLAGS); l.keymap == nil {
		l.Close()
		return nil, errors.New("the keymap cannot be read")
	}
	l.state = C.xkb_state_new(l.keymap)
	lang := "C"
	for _, v := range []string{"LANG", "LC_CTYPE", "LC_ALL"} { // the last one set wins
		if s := os.Getenv(v); s != "" {
			lang = s
		}
	}
	c := C.CString(lang)
	defer C.free(unsafe.Pointer(c))
	if t := C.xkb_compose_table_new_from_locale(l.ctx, c, C.XKB_COMPOSE_COMPILE_NO_FLAGS); t != nil {
		l.compose = C.xkb_compose_state_new(t, C.XKB_COMPOSE_STATE_NO_FLAGS)
		C.xkb_compose_table_unref(t)
	}
	return l, nil
}

func (l *Layout) Close() {
	if l == nil {
		return
	}
	C.xkb_compose_state_unref(l.compose)
	C.xkb_state_unref(l.state)
	C.xkb_keymap_unref(l.keymap)
	C.xkb_context_unref(l.ctx)
}

// Hold sets the modifiers and the active layout.
func (l *Layout) Hold(depressed, latched, locked, group uint32) {
	C.xkb_state_update_mask(l.state, C.xkb_mod_mask_t(depressed), C.xkb_mod_mask_t(latched), C.xkb_mod_mask_t(locked), 0, 0, C.xkb_layout_index_t(group))
}

// Press is what a key does now: its name, and the text it types, if any.
func (l *Layout) Press(code uint32) (name, text string, ctrl bool) {
	k := C.xkb_keycode_t(code + 8)
	sym := C.xkb_state_key_get_one_sym(l.state, k)
	var b [64]C.char
	mod := C.CString("Control")
	defer C.free(unsafe.Pointer(mod))
	ctrl = C.xkb_state_mod_name_is_active(l.state, mod, C.XKB_STATE_MODS_EFFECTIVE) > 0
	if l.compose != nil && !ctrl {
		C.xkb_compose_state_feed(l.compose, sym)
		switch C.xkb_compose_state_get_status(l.compose) {
		case C.XKB_COMPOSE_COMPOSING:
			return "", "", false
		case C.XKB_COMPOSE_CANCELLED:
			C.xkb_compose_state_reset(l.compose)
			return "", "", false
		case C.XKB_COMPOSE_COMPOSED:
			C.xkb_compose_state_get_utf8(l.compose, &b[0], C.size_t(len(b)))
			C.xkb_compose_state_reset(l.compose)
			return "", C.GoString(&b[0]), false
		}
	}
	C.xkb_keysym_get_name(sym, &b[0], C.size_t(len(b)))
	name = C.GoString(&b[0])
	if C.xkb_state_key_get_utf8(l.state, k, &b[0], C.size_t(len(b))) > 0 {
		if text = C.GoString(&b[0]); text != "" && (text[0] < ' ' || text[0] == 0x7f) {
			text = ""
		}
	}
	return name, text, ctrl
}

// Repeats reports whether holding the key types it again.
func (l *Layout) Repeats(code uint32) bool {
	return C.xkb_keymap_key_repeats(l.keymap, C.xkb_keycode_t(code+8)) != 0
}
