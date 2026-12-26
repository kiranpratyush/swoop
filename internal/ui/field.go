package ui

import (
	"image"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/vector"
)

// Stroke is one press of a key while the panel has the keyboard. Name is that of X11, such
// as "Return"; Text is what the key types on the user's layout, if anything.
type Stroke struct {
	Name, Text string
	Ctrl       bool
}

// field is a line of text being written.
type field struct {
	text  string
	caret int // in bytes
}

// press edits the text. paste is asked for the clipboard if that is what the key means.
func (f field) press(s Stroke, paste func() string) field {
	before, after := f.text[:f.caret], f.text[f.caret:]
	back := func() int { _, n := utf8.DecodeLastRuneInString(before); return len(before) - n }
	word := func() int { // where the word before the caret starts
		t := strings.TrimRightFunc(before, unicode.IsSpace)
		return strings.LastIndexFunc(t, unicode.IsSpace) + 1
	}
	insert := func(t string) field {
		t = strings.Join(strings.FieldsFunc(t, func(r rune) bool { return r == '\n' || r == '\r' || r == '\t' }), " ")
		if len(f.text)+len(t) > 8000 {
			return f
		}
		return field{before + t + after, len(before) + len(t)}
	}
	switch s.Name {
	case "BackSpace":
		n := back()
		if s.Ctrl {
			n = word()
		}
		return field{before[:n] + after, n}
	case "Delete", "KP_Delete":
		_, n := utf8.DecodeRuneInString(after)
		return field{before + after[n:], f.caret}
	case "Left", "KP_Left":
		if s.Ctrl {
			return field{f.text, word()}
		}
		return field{f.text, back()}
	case "Right", "KP_Right":
		_, n := utf8.DecodeRuneInString(after)
		if s.Ctrl {
			t := strings.TrimLeftFunc(after, unicode.IsSpace)
			if n = strings.IndexFunc(t, unicode.IsSpace); n < 0 {
				n = len(t)
			}
			n += len(after) - len(t)
		}
		return field{f.text, f.caret + n}
	case "Home", "KP_Home":
		return field{f.text, 0}
	case "End", "KP_End":
		return field{f.text, len(f.text)}
	}
	if s.Ctrl {
		switch s.Name {
		case "v", "V":
			return insert(paste())
		case "u":
			return field{after, 0}
		case "w":
			n := word()
			return field{before[:n] + after, n}
		case "a":
			return field{f.text, 0}
		case "e":
			return field{f.text, len(f.text)}
		}
		return f
	}
	return insert(s.Text)
}

const fieldLines = 5 // shown at once

// rows breaks text into the byte ranges that fit a width, and says which holds the caret.
func (f field) rows(face font.Face, width int) (rows [][2]int, at int) {
	start, space := 0, -1
	for i, r := range f.text {
		end := i + utf8.RuneLen(r)
		if font.MeasureString(face, f.text[start:end]).Ceil() > width && i > start {
			cut := i
			if space > start {
				cut = space
			}
			rows = append(rows, [2]int{start, cut})
			start, space = cut, -1
		}
		if r == ' ' {
			space = end
		}
	}
	rows = append(rows, [2]int{start, len(f.text)})
	for i, r := range rows {
		if f.caret >= r[0] {
			at = i
		}
	}
	if from := max(0, at-fieldLines+1); from > 0 || len(rows) > fieldLines {
		rows = rows[from:min(len(rows), from+fieldLines)]
		at -= from
	}
	return rows, at
}

const fieldPad = 10

func (p *painter) fieldHeight(f field) int {
	rows, _ := f.rows(p.body, panelWidth-2*pad-2*fieldPad)
	return len(rows)*lineHeight(p.body) + 2*fieldPad - 4
}

// field draws the text with its caret in a box at height y of the panel.
func (p *painter) field(img *image.RGBA, f field, y int) {
	h := p.fieldHeight(f)
	x0, y0, x1, y1 := float32(pad-4), float32(y), float32(panelWidth-pad+4), float32(y+h)
	fill(img, func(z *vector.Rasterizer) { rounded(z, x0, y0, x1, y1, 10) }, p.accent)
	fill(img, func(z *vector.Rasterizer) { rounded(z, x0+1.5, y0+1.5, x1-1.5, y1-1.5, 8.5) }, mix(p.back, p.text, 0.08))
	rows, at := f.rows(p.body, panelWidth-2*pad-2*fieldPad)
	left, line := pad+fieldPad-4, lineHeight(p.body)
	if f.text == "" {
		write(img, p.body, "What should I do?", left+4, y+fieldPad-2+line-descent(p.body), p.dim)
	}
	for i, r := range rows {
		base := y + fieldPad - 2 + (i+1)*line - descent(p.body)
		write(img, p.body, f.text[r[0]:r[1]], left, base, p.text)
		if i == at {
			x := float32(left + font.MeasureString(p.body, f.text[r[0]:f.caret]).Ceil())
			top := float32(y + fieldPad - 2 + i*line)
			fill(img, func(z *vector.Rasterizer) { rounded(z, x, top+1, x+2, top+float32(line)-1, 1) }, p.accent)
		}
	}
}
