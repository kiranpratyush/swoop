package loop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

// Resumed begins every message that carries on a job. Such a message says all there is to
// know, so the conversation before it can go.
const Resumed = "(Still on the same job"

// passiveMark notes that several wakes after screen changes produced no action, signalling
// a planner (if any) to inspect if the hands still wait without acting.
const passiveMark = "(The screen has changed several times while you waited without acting"

// job is what has to survive for as long as it takes, whatever happens to a conversation.
// It is kept as it was said: what any of it means is for the hands to judge.
type job struct {
	goal  string
	said  []string // what the user said since, the latest
	notes []string // where it stood, the latest few
	prior string   // the job before this one, in case the user means that
	asked string   // a question of the hands that is still open
	goes  bool     // the hands have said that it goes on

	unfinished bool // it was given up for now

	began, ended time.Time
}

func newJob(task string) *job {
	return &job{goal: clip(task, 1200), began: time.Now()}
}

// hear files what the user says while the job runs.
func (j *job) hear(s string) {
	j.asked = ""
	j.said = keepLast(j.said, clip(strings.Join(strings.Fields(s), " "), 250), 15)
}

func keepLast(l []string, s string, n int) []string {
	if len(l) > 0 && l[len(l)-1] == s {
		return l
	}
	return append(l[max(0, len(l)-n+1):], s)
}

func (j *job) String() string {
	var b strings.Builder
	b.WriteString("The job: " + j.goal)
	list := func(title string, l []string) {
		if len(l) > 0 {
			b.WriteString("\n" + title + "\n- " + strings.Join(l, "\n- "))
		}
	}
	list("What the user said since, oldest first, some of it perhaps misheard:", j.said)
	list("Your notes so far, oldest first:", j.notes)
	if j.prior != "" {
		b.WriteString("\n" + j.prior)
	}
	return b.String()
}

// Watcher is a World that can wait for something to happen without a model looking on.
type Watcher interface {
	// Watch returns when the screen has changed, but not before earliest, and after latest
	// in any case. It holds back while the user is moving the mouse.
	Watch(ctx context.Context, earliest, latest time.Duration) (changed bool, err error)
	Begin()
	Progress() (turns, still int)
	// Overheard passes on what the user says without interrupting: the hands learn of it
	// with whatever they see next. Unheard takes back what did not get that far.
	Overheard(string)
	Unheard() []string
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
	paused    time.Duration
	last      *job // the one before, if it went on
	asking    atomic.Bool
	waits     atomic.Bool

	mu     sync.Mutex
	asides []string
}

// Stretches is how many the last job took.
func (l *Long) Stretches() int { return l.stretches }

// Paused is how long the last job spent between stretches, waiting for something to do.
func (l *Long) Paused() time.Duration { return l.paused }

// Asking reports that the hands have put a question to the user in the middle of a job.
func (l *Long) Asking() bool { return l.asking.Load() }

// Waits reports that the hands do nothing now but wait for something to happen.
func (l *Long) Waits() bool { return l.waits.Load() }

// Aside tells of something that was done for the user without any model. They all learn of
// it with the next request, so that "undo that" and "open it again" mean something.
func (l *Long) Aside(what string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asides = keepLast(l.asides, clip(strings.Join(strings.Fields(what), " "), 100), 8)
}

const asideMark = "\n(Since the last request, swoop itself did at once what the user asked for: "

func (l *Long) takeAsides() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.asides) == 0 {
		return ""
	}
	s := asideMark + strings.Join(l.asides, "; ") + ")"
	l.asides = nil
	return s
}

const (
	maxStretches = 5 // in a row that ran out of turns without the hands saying where they are
	maxWait      = time.Minute
	minWait      = 2 * time.Second
	fastWait     = time.Second      // earliest wake right after an active turn
	passiveLimit = 3                // consecutive no-op wakes on screen change before escalating
	reopen       = 15 * time.Minute // for how long the last job may still be meant
	answerIn     = 20 * time.Second // to a question, before going on without an answer
)

// backoff chooses how soon and how late to wake again. Right after an active turn it wakes
// quickly on screen changes; repeated no-op wakes back off smoothly up to maxWait even when
// the model asks for a short interval.
func backoff(wait time.Duration, quiet int) (earliest, latest time.Duration) {
	if quiet == 0 {
		return min(wait, fastWait), wait
	}
	step := min(maxWait, minWait<<min(quiet-1, 5))
	latest = wait
	if quiet >= passiveLimit && latest < step {
		latest = step
	}
	return min(latest, step), latest
}

var retry = []time.Duration{3 * time.Second, 15 * time.Second, 45 * time.Second}

func (l *Long) Run(ctx context.Context, task string, steer <-chan string) (reply string, err error) {
	j := newJob(task)
	if l.last != nil && time.Since(l.last.ended) < reopen {
		j.prior = clip(fmt.Sprintf("(Your last job stopped %s ago before it was finished. If the user means that one, take it up where you left it; otherwise it is over. %s)", ago(time.Since(l.last.ended)), l.last), 3000)
		task += "\n" + j.prior
	}
	task += l.takeAsides()
	l.last, l.stretches, l.paused = nil, 0, 0
	defer func() {
		if err != nil || j.unfinished {
			j.ended = time.Now()
			l.last = j
		}
	}()
	quiet, passive, failed, breathless, unanswered := 0, 0, 0, 0, 0
	lastChanged := false
	for {
		l.stretches++
		l.World.Begin()
		l.asking.Store(false)
		reply, heard, err := l.stretch(ctx, task, steer, j.goes)
		for _, s := range heard {
			j.hear(s)
		}
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		wait, note, more := Ongoing(reply)
		j.goes = j.goes || more
		yield := err != nil && j.goes && l.Taken(err)
		turns, still := l.World.Progress()
		reply = strings.TrimSpace(reply)
		question := err == nil && !more && asks(reply)
		unheard := l.World.Unheard()
		if turns > 0 || len(heard) > 0 {
			unanswered = 0
		}
		if more && turns == 0 && len(heard) == 0 && lastChanged {
			passive++
		} else if turns > 0 || len(heard) > 0 || !more {
			passive = 0
		}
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
		case more:
			failed, breathless = 0, 0
		case len(unheard) > 0: // said just as they finished
		case !j.goes:
			return result(reply), nil
		case reply == "-": // that was not meant for us, so carry on
			wait = 5 * time.Second
		case question && unanswered < 2: // the job does not hang on one misheard word
			unanswered++
			j.asked, note, wait = clip(reply, 300), reply, answerIn
			l.asking.Store(true)
		default:
			j.unfinished = question
			return result(reply), nil
		}
		if time.Since(j.began) > l.Max {
			j.unfinished = true
			return "I stopped after " + ago(l.Max) + ". So far: " + note + " Say continue to go on.", nil
		}
		if l.Spent != nil {
			if err := l.Spent(); err != nil {
				j.unfinished = true
				return fmt.Sprintf("I paused: %v. So far: %s", err, note), nil
			}
		}
		if !yield && !question && note != "" {
			j.notes = keepLast(j.notes, clip(note, 250), 6)
		}
		if l.Tell != nil && note != "" {
			l.Tell(note)
		}
		// Looking without finding anything to do costs as much as working. The more often
		// that happens, the longer until the next look.
		if quiet++; turns > 0 || len(heard) > 0 {
			quiet = 0
		}
		happened := ""
		lastChanged = false
		if len(unheard) > 0 && !yield {
			happened = j.told(unheard...)
		} else if wait > 0 {
			earliest, latest := backoff(wait, quiet)
			if yield || question {
				earliest, latest = wait, wait
			}
			fmt.Fprintf(l.Log, "  ongoing (%s): %s; looking again within %s\n", ago(time.Since(j.began)), note, latest)
			t0 := time.Now()
			changed, said, err := l.pause(ctx, earliest, latest, steer)
			l.paused += time.Since(t0)
			if err != nil {
				return "", err
			}
			switch {
			case said != "":
				happened = j.told(said)
				j.hear(said)
				quiet, passive, unanswered = 0, 0, 0
			case changed:
				lastChanged = true
				happened = fmt.Sprintf("The screen changed after %s.", ago(time.Since(t0)))
			default:
				happened = fmt.Sprintf("The screen did not change for %s.", ago(time.Since(t0)))
			}
		}
		if lastChanged && passive >= passiveLimit-1 && (passive+1)%passiveLimit == 0 {
			happened += "\n" + passiveMark + ". Look closely at what is happening now before waiting again.)"
		}
		if question && j.asked != "" {
			happened += fmt.Sprintf(" You asked the user %q and they did not answer. Decide it yourself if there is a sensible way and it is not on your ask-first list; otherwise go on with the rest of the job. Do not ask it again.", j.asked)
			j.asked = ""
		}
		task = j.next(happened) + l.takeAsides()
	}
}

// told is how the hands learn what the user said while they were not at work.
func (j *job) told(said ...string) string {
	s := "The user now says: " + strings.Join(said, "\nand: ") + "\n"
	if j.asked != "" {
		s += fmt.Sprintf("You had asked them: %q. ", j.asked)
	}
	return s + "Judge what they mean by it: something to do for the job or beside it, a wish for the rest of the job, a push to look sooner and more often, or the end of the job. If it makes no sense here, it was misheard or not meant for you: ignore it."
}

// next is the message that sends the hands back to work.
func (j *job) next(happened string) string {
	return Resumed + ", " + ago(time.Since(j.began)) + " in.)\n" + j.String() + "\n\n" + strings.TrimSpace(happened) +
		"\nThe user may have used the computer meanwhile, so make sure you are in the right window. Carry on by yourself, and end with ONGOING <seconds>: <where it stands>, or with DONE: <result> when all of it is finished, cannot go on, or the user called it off. If only the user can end it, only they do."
}

func ago(d time.Duration) string {
	if d < 2*time.Minute {
		return fmt.Sprintf("%.0f seconds", d.Seconds())
	}
	return fmt.Sprintf("%.0f minutes", d.Minutes())
}

// urgent are words that may call off what the hands are about to do. They only decide how
// soon the hands hear of it: anything else said over work in progress reaches them with
// their next look, because breaking off costs the whole turn, and much of what a
// microphone picks up was not meant for them.
var urgent = regexp.MustCompile(`(?i)\b(no|nope|not|never|stop|wait|hold on|cancel|abort|quit|close|enough|wrong|instead|actually|rather|undo|forget|leave|change|changed|i (said|meant|mean)|(don|doesn|didn|isn|won)['’]?t)\b`)

// stretch lets the hands work once, noting what the user says to them meanwhile. During a
// job that goes on, that need not disturb them in the middle of a step, nor does it
// otherwise once they are at work, unless it sounds urgent.
func (l *Long) stretch(ctx context.Context, task string, steer <-chan string, goes bool) (reply string, heard []string, err error) {
	type outcome struct {
		reply string
		err   error
	}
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
				if turns, _ := l.World.Progress(); goes || turns > 0 && !urgent.MatchString(s) {
					l.World.Overheard(s)
					continue
				}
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
	l.waits.Store(true)
	defer l.waits.Store(false)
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

// asks reports a reply that waits for an answer.
func asks(reply string) bool {
	r := []rune(strings.TrimSpace(reply))
	return len(r) > 0 && strings.ContainsRune("?？؟", r[len(r)-1])
}

// Steady wraps the hands themselves, below any planner, and has them check their own work
// once where something is easily dropped: in a request of many words, or a job that has
// been going on. What is missing, and whether it goes on, is theirs to find.
type Steady struct{ Hands }

// manyWords is the length from which a request is likely to have several parts.
const manyWords = 25

var isDone = regexp.MustCompile(`(?s)^\W*DONE\b\W*(.*)$`)

func (s Steady) Run(ctx context.Context, task string, steer <-chan string) (string, error) {
	reply, err := s.Hands.Run(ctx, task, steer)
	if err != nil {
		return "", err
	}
	said, _, _ := strings.Cut(task, "\n")
	again := strings.HasPrefix(task, Resumed)
	if strings.TrimSpace(reply) == "-" || isOngoing(reply) || asks(reply) || again && isDone.MatchString(reply) || !again && len(strings.Fields(said)) < manyWords {
		return result(reply), nil
	}
	what := "The request was: " + clip(said, 1200)
	if again {
		what = "It is about the job described above."
	}
	reply, err = s.Hands.Run(ctx, "(Check, from swoop itself. "+what+"\nCompare it, part by part, with what you have done. What was reported as carried out, and what you have seen since, is proof enough: do not open or look at anything again only to make sure. If something is missing or wrong, do it now. When all of it is done, reply DONE: <your last reply to the user, corrected if need be>. If there will be more to do later, or only the user can end it, reply ONGOING <seconds>: <where it stands>.)", steer)
	return result(reply), err
}

// result strips the keyword from a reply that says that all is done.
func result(reply string) string {
	if m := isDone.FindStringSubmatch(reply); m != nil {
		return cmp.Or(m[1], "Done.")
	}
	return reply
}
