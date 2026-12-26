package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"swoop/internal/desktop"
	"swoop/internal/platform"
	"swoop/internal/speech"
)

// Values of -cowork besides the name of a screen.
const (
	askFirst = "ask"
	noCowork = "off"
)

// share settles at the start whether swoop works beside the user on a screen of its own,
// and on which. Nothing of it is kept: screens come and go.
func share(desk *desktop.Desktop, want string, in *os.File, out io.Writer) error {
	if want == noCowork || want == "" {
		return nil
	}
	ms := desk.Sharable()
	if want != askFirst {
		if ms == nil {
			return fmt.Errorf("-cowork %s: that takes two screens, and a system that says when you are at the keyboard", want)
		}
		return desk.Share(want)
	}
	if ms == nil || !terminal(in) {
		return nil
	}
	return desk.Share(guide{bufio.NewReader(in), out}.screen(ms))
}

// screen asks which one swoop may have. Empty is none.
func (g guide) screen(ms []platform.Monitor) string {
	g.say("You have %d screens. swoop can work on one of them while you use the other.", len(ms))
	preset := ""
	for i, m := range ms {
		about := fmt.Sprintf("%d x %d", m.At.Dx(), m.At.Dy())
		if m.Builtin {
			about += ", built in"
		}
		if m.Focused {
			about += ", where you are now"
		} else if preset == "" {
			preset = strconv.Itoa(i + 1)
		}
		g.say("  %d  %s (%s)", i+1, m.Name, about)
	}
	g.say("  0  none: swoop works wherever you are, and stops when you move the mouse")
	for range 3 {
		a := g.ask("Which one is for swoop?", preset)
		n, err := strconv.Atoi(a)
		if err == nil && n >= 1 && n <= len(ms) {
			return ms[n-1].Name
		}
		if err == nil && n == 0 {
			return ""
		}
		g.say("  Please give one of the numbers.")
	}
	return ""
}

var (
	workOn   = regexp.MustCompile(`^(?:you )?work on (?:the |my )?(.+?)(?: (?:screen|monitor|display))?$`)
	workHere = regexp.MustCompile(`^(?:stop (?:co working|coworking|co-working)|(?:you )?work (?:where i am|on my screen|here|with me))$`)
)

// cowork moves swoop to another screen, or back to the user, when they say so.
func (s *session) cowork(e event) bool {
	said := speech.Clean(e.text)
	if workHere.MatchString(said) {
		if s.desk.Shares() == "" {
			return false
		}
		s.desk.Share("")
		s.ui.Idle("✓ working where you are", false)
		return true
	}
	m := workOn.FindStringSubmatch(said)
	if m == nil {
		return false
	}
	ms := s.desk.Sharable()
	from := s.desk.Shares()
	if from == "" {
		for _, x := range ms {
			if x.Focused {
				from = x.Name
			}
		}
	}
	to, ok := s.desk.Screen(m[1], platform.Window{Monitor: from})
	if !ok || ms == nil || s.desk.Share(to.Name) != nil {
		return false // "work on the report"
	}
	s.ui.Monitor(to.Name)
	s.ui.Idle("✓ working on "+strings.TrimSpace(to.Name), false)
	return true
}
