package loop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrTurns ends a run that took very many turns. The job may still be going well.
var ErrTurns = errors.New("too many turns")

// ongoing is how the hands say that a job is not finished but there is nothing to do yet.
var ongoing = regexp.MustCompile(`(?s)^\W*ONGOING\W+(\d+)\s*(?:s|sec|seconds)?\b\W*(.*)$`)

// Ongoing reads such a reply: how long to wait at most, and where the job stands.
func Ongoing(reply string) (wait time.Duration, note string, ok bool) {
	m := ongoing.FindStringSubmatch(strings.TrimSpace(reply))
	if m == nil {
		return 0, "", false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n > 3600 {
		n = 3600
	}
	return time.Duration(n) * time.Second, strings.Join(strings.Fields(m[2]), " "), true
}

// lasting finds the words of a job that goes on.
var lasting = regexp.MustCompile(`(?i)\b(keep (on )?\w+ing|keep (an eye|at it|going|trying|track)|carry on|continue|until|till|whenever|when(ever)? (it|he|she|they|someone|the|a|an|my)\b.* (finish\w*|done|comes?|arrives?|repl\w+|answers?|ends?|appears?|changes?|says?|ready)|` +
	`(each|every) (time|minute|hour|few|\d+)|monitor (the|this|that|my|it|for)|watch (for|the|this|that|it|my)|wait (for|until|till)|play (the|this|a|with|against|it)?.*\b(game|others?|round|match)|one by one|go through (all|every|each|the|my))\b`)

const reminder = "\n(This may be a job that goes on. If so, do not end it with an ordinary reply while there is more to come: reply ONGOING <seconds>: <where it stands>, and you are woken when the screen changes.)"

// Resumed begins every message that carries on a job. Such a message says all there is to
// know, so the conversation before it can go.
const Resumed = "(Still on the same job; the user has said nothing new.)"

// Watcher is a World that can wait for something to happen without a model looking on.
type Watcher interface {
	// Watch returns when the screen has changed, but not before earliest, and after latest
	// in any case. It holds back while the user is moving the mouse.
	Watch(ctx context.Context, earliest, latest time.Duration) (changed bool, err error)
	Begin()
	Progress() (turns, still int)
}

// Long keeps other hands at a job for as long as it takes: games, watching for something,
// long lists. They work in stretches, and between those nothing runs that costs money.
type Long struct {
	Hands
	World Watcher
	Log   io.Writer

	Tell  func(note string) // where the job stands; may be nil
	Max   time.Duration     // the longest a job may take
	Taken func(error) bool  // whether the user took the mouse, which only pauses a job that goes on
	Spent func() error      // says when to stop for the sake of the user's budget; may be nil

	stretches int
}

// Stretches is how many the last job took.
func (l *Long) Stretches() int { return l.stretches }

const (
	maxStretches = 5 // in a row that ran out of turns without the hands saying where they are
	maxWait      = time.Minute
)

var retry = []time.Duration{3 * time.Second, 15 * time.Second, 45 * time.Second}

func (l *Long) Run(ctx context.Context, task string, steer <-chan string) (string, error) {
	began := time.Now()
	job, notes := task, []string(nil)
	quiet, failed, breathless := 0, 0, 0
	l.stretches = 0
	first, _, _ := strings.Cut(task, "\n")
	goesOn := lasting.MatchString(first)
	if goesOn {
		task += reminder
	}
	for {
		l.stretches++
		l.World.Begin()
		reply, heard, err := l.stretch(ctx, task, steer)
		for _, s := range heard {
			job += "\nLater the user said: " + s
		}
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		wait, note, more := Ongoing(reply)
		goesOn = goesOn || more
		yield := err != nil && goesOn && l.Taken(err)
		turns, still := l.World.Progress()
		switch {
		case yield:
			wait, note = 5*time.Second, "paused while you use the mouse; say stop to end it"
		case errors.Is(err, ErrTurns) && still < 5 && breathless < maxStretches:
			breathless++
			note = "worked through many steps"
		case err != nil && !errors.Is(err, ErrTurns) && l.stretches > 1 && failed < len(retry) && !l.Taken(err):
			fmt.Fprintf(l.Log, "  %v; trying again in %s\n", err, retry[failed])
			wait, note = retry[failed], "had a problem and is trying again"
			failed++
		case err != nil:
			return "", err
		case strings.TrimSpace(reply) == "-" && len(notes) > 0: // that was not meant for us, so carry on
			wait, note = 10*time.Second, notes[len(notes)-1]
		case !more:
			return reply, nil
		default:
			failed, breathless = 0, 0
		}
		if time.Since(began) > l.Max {
			return "I stopped after " + ago(l.Max) + ". So far: " + note + " Say continue to go on.", nil
		}
		if l.Spent != nil {
			if err := l.Spent(); err != nil {
				return fmt.Sprintf("I paused: %v. So far: %s", err, note), nil
			}
		}
		if !yield && (len(notes) == 0 || notes[len(notes)-1] != note) {
			notes = append(notes, note)
			notes = notes[max(0, len(notes)-6):]
		}
		if l.Tell != nil {
			l.Tell(note)
		}
		// Looking without finding anything to do costs as much as working. The more often
		// that happens, the longer until the next look.
		if quiet++; turns > 0 {
			quiet = 0
		}
		happened := ""
		if wait > 0 {
			fmt.Fprintf(l.Log, "  ongoing (%s): %s; looking again within %s\n", ago(time.Since(began)), note, wait)
			t0 := time.Now()
			earliest := min(maxWait, wait, 2*time.Second<<min(quiet, 5))
			if yield {
				earliest = wait
			}
			changed, said, err := l.pause(ctx, earliest, wait, steer)
			if err != nil {
				return "", err
			}
			if said != "" {
				job += "\nLater the user said: " + said
				task = Redirected(said) + "\n\nYou were in the middle of this job:\n" + about(job, notes) + "\nIf it is to go on, end with ONGOING again."
				continue
			}
			happened = fmt.Sprintf(" The screen did not change for %s.", ago(time.Since(t0)))
			if changed {
				happened = fmt.Sprintf(" The screen changed after %s.", ago(time.Since(t0)))
			}
		}
		task = Resumed + "\n" + about(job, notes) + fmt.Sprintf("\n%s in.%s The user may have used the computer meanwhile, so make sure you are in the right window. "+
			"Carry on, and end with ONGOING <seconds>: <where it stands>. Reply without it only when all of it is done, the user has to decide something, or it cannot go on.", ago(time.Since(began)), happened)
	}
}

func about(job string, notes []string) string {
	if len(notes) == 0 {
		return "The job: " + job
	}
	return "The job: " + job + "\nYour notes so far, oldest first:\n- " + strings.Join(notes, "\n- ")
}

func ago(d time.Duration) string {
	if d < 2*time.Minute {
		return fmt.Sprintf("%.0f seconds", d.Seconds())
	}
	return fmt.Sprintf("%.0f minutes", d.Minutes())
}

// stretch lets the hands work once, noting what the user says to them meanwhile.
func (l *Long) stretch(ctx context.Context, task string, steer <-chan string) (string, []string, error) {
	type outcome struct {
		reply string
		err   error
	}
	var heard []string
	for {
		inner, done := make(chan string, 16), make(chan outcome, 1)
		go func() {
			r, err := l.Hands.Run(ctx, task, inner)
			done <- outcome{r, err}
		}()
		var o outcome
		for working := true; working; {
			select {
			case o = <-done:
				working = false
			case s, ok := <-steer:
				if !ok {
					steer = nil
					continue
				}
				heard = append(heard, s)
				select {
				case inner <- s:
				default:
				}
			}
		}
		if o.err != nil || len(inner) == 0 {
			return o.reply, heard, o.err
		}
		task = Redirected(<-inner) // said just as they finished
	}
}

// pause waits for the screen or the user, whichever comes first.
func (l *Long) pause(parent context.Context, earliest, latest time.Duration, steer <-chan string) (changed bool, said string, err error) {
	ctx, cancel := context.WithCancel(parent)
	type outcome struct {
		changed bool
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		c, err := l.World.Watch(ctx, earliest, latest)
		done <- outcome{c, err}
	}()
	defer cancel()
	for {
		select {
		case o := <-done:
			if parent.Err() != nil {
				return false, "", context.Cause(parent)
			}
			return o.changed, "", o.err
		case s, ok := <-steer:
			if !ok {
				steer = nil
				continue
			}
			cancel()
			<-done // it must have let go of the screen
			return false, s, nil
		}
	}
}

// Steady wraps the hands themselves, below any planner, and catches a job that they drop
// while it goes on. They are told how to say so, but a small model forgets.
type Steady struct {
	Hands
	Ask bool // make sure of it before a job ends; for when no planner checks the result
}

var (
	pending  = regexp.MustCompile(`(?i)\b(waiting (for|until|till)|(hold|holding|wait) (off|on|until|till)|watching (for|until)|standing by|keep(ing)? (watching|checking|waiting|an eye)|i.?ll (wait|keep|continue|press|click|check|carry|go on|guess|try)|haven.t (pressed|clicked)|not (pressing|clicking) (it )?yet|until (it|the)\b.*\b(changes|says|appears))`)
	finished = regexp.MustCompile(`(?i)\b(game over|(is|are) (over|finished|complete|completed)|you won|say (so|the word|when)|tell me)\b`)
)

func (s Steady) Run(ctx context.Context, task string, steer <-chan string) (string, error) {
	reply, err := s.Hands.Run(ctx, task, steer)
	first, _, _ := strings.Cut(task, "\n")
	switch {
	case err != nil || reply == "-" || isOngoing(reply) || strings.HasSuffix(strings.TrimSpace(reply), "?"),
		!strings.HasPrefix(task, Resumed) && !lasting.MatchString(first):
	case pending.MatchString(reply) && !finished.MatchString(reply):
		return "ONGOING 10: " + reply, nil
	case s.Ask:
		return s.Hands.Run(ctx, "(Check, from swoop itself: is every part of that job finished? If it is, or if only the user can get it further, repeat your last reply. If not, carry on, or reply ONGOING <seconds>: <where it stands>.)", steer)
	}
	return reply, err
}
