package tool

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// Request is what the user is asked before a tool may go ahead.
type Request struct {
	Title string // what kind of thing it is: "Run a command"
	Text  string // exactly what will happen, word for word
	Place string // where: a folder, a window; may be empty
}

// A request is refused if the user could not see all of it.
const (
	lineRunes = 28 // so many of the widest letters fit in a line of the panel
	mostLines = 24
)

// Check reports why a request must not even be asked: whoever approves it has to see the
// whole of what they approve, and see it as it is.
func (r Request) Check() error {
	if strings.TrimSpace(r.Text) == "" {
		return errors.New("there is nothing to approve")
	}
	lines := 0
	for _, l := range strings.Split(r.Text, "\n") {
		lines += 1 + len([]rune(strings.ReplaceAll(l, "\t", "    ")))/lineRunes
	}
	if lines > mostLines {
		return fmt.Errorf("this is too long for the user to check (%d characters). Do it in smaller steps", len([]rune(r.Text)))
	}
	for _, c := range r.Text {
		if c == '\n' || c == '\t' {
			continue
		}
		if !unicode.IsPrint(c) || unicode.In(c, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) || c == '\u2800' {
			return fmt.Errorf("it holds a character that the user could not see (%U). Leave that out", c)
		}
	}
	return nil
}
