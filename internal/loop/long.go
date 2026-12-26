package loop

import (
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

	"swoop/internal/speech"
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

const reminder = "\n(This may be a job that goes on. If so, do not end it with an ordinary reply while there is more to come: reply ONGOING <seconds>: <where it stands>, and you are woken when the screen changes. Reply DONE: <result> when all of it is finished or the user calls it off.)"

// Resumed begins every message that carries on a job. Such a message says all there is to
// know, so the conversation before it can go.
const Resumed = "(Still on the same job"

var (
	// nudge finds words that only ask to get on with it.
	nudge = regexp.MustCompile(`^(?:(?:check|look|continue|resume|proceed|retry|carry on|go on|go ahead|keep going|keep at it|keep trying|try|do)(?: (?:it|that|again|once more|now|one more time|doing it|trying|checking))*|again|now|come on|next one)$`)
	// openEnded finds a job that only the user ends.
	openEnded = regexp.MustCompile(`(?i)\b(until|till|unless) (i|we) (say|tell|ask|stop|come|am|call|want)\b|\b(don.t|do not|never) stop\b|\bnon.?stop\b`)
	// rule finds a wish about the whole job rather than about the next step.
	rule = regexp.MustCompile(`(?i)\b(don.t|do not|never|always|only|every|each|until|till|unless|instead of|from now on|without|make sure|must|prefer)\b`)
)

// remark finds a judgement on what was just done.
var remark = regexp.MustCompile(`^(?:no+ )*(?:(?:it|that|this|they|these|those|you)(?: \w+)? )?(?:(?:does ?n.t|do ?n.t|does not|do not|is ?n.t|is not|not|did ?n.t|did not) (?:\w+ )?(?:look|sound|seem|right|good|nice|correct|like|great|properly|what)|(?:is |was |looks |sounds )?(?:wrong|bad|ugly|terrible|awful|boring)\b|(?:make|do|draw|write|try|say) (?:it|that|this|them|a) ?\w* ?(?:better|properly|nicer|good|again|differently|shorter|longer|simpler|bigger|smaller|funnier)\b|(?:better|properly|nicer|shorter|longer|simpler|bigger|smaller|funnier)\b)`)

const remarkMark = "\n(This is about what you did last, "

func isRemark(said string) bool {
	first, _, _ := strings.Cut(said, "\n")
	return remark.MatchString(speech.Clean(first))
}

func isNudge(said string) bool {
	first, _, _ := strings.Cut(said, "\n")
	return nudge.MatchString(speech.Clean(first))
}

// job is what has to survive for as long as it takes, whatever happens to a conversation.
type job struct {
	goal  string
	rules []string // what the user added that holds throughout
	said  []string // their other remarks, the latest few
	notes []string // where it stood, the latest few
	asked string   // a question of the hands that is still open
	open  bool     // only the user ends it
	goes  bool     // it is known to go on

	began, ended time.Time
}

func newJob(task string) *job {
	first, _, _ := strings.Cut(task, "\n")
	return &job{goal: clip(task, 1200), goes: lasting.MatchString(first), open: openEnded.MatchString(first), began: time.Now()}
}

// hear files what the user says while the job runs.
func (j *job) hear(s string) {
	first, _, _ := strings.Cut(s, "\n")
	j.asked = ""
	j.goes = j.goes || lasting.MatchString(first)
	j.open = j.open || openEnded.MatchString(first)
	if isNudge(s) {
		return
	}
	if s = clip(strings.Join(strings.Fields(s), " "), 250); rule.MatchString(first) {
		j.rules = keepLast(j.rules, s, 8)
	} else {
		j.said = keepLast(j.said, s, 5)
	}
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
	list("What the user added, which holds throughout:", j.rules)
	list("Their latest remarks, some perhaps misheard:", j.said)
	list("Your notes so far, oldest first:", j.notes)
	return b.String()
}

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
	last      *job // the one before, if it went on
	before    struct{ task, reply string }
	asking    atomic.Bool

	mu     sync.Mutex
	asides []string
}

// Stretches is how many the last job took.
func (l *Long) Stretches() int { return l.stretches }

// Asking reports that the hands have put a question to the user in the middle of a job.
func (l *Long) Asking() bool { return l.asking.Load() }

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
	reopen       = 15 * time.Minute // for how long "continue" means the last job
	answerIn     = 20 * time.Second // to a question, before going on without an answer
)

var retry = []time.Duration{3 * time.Second, 15 * time.Second, 45 * time.Second}

func (l *Long) Run(ctx context.Context, task string, steer <-chan string) (reply string, err error) {
	j := newJob(task)
	aside := l.takeAsides()
	if l.last != nil && isNudge(task) && time.Since(l.last.ended) < reopen {
		j = l.last
		j.began = time.Now()
		task = j.next("The user says: "+clip(task, 100)+". So it was not finished, or there is more to do now.") + aside
	} else {
		if isRemark(task) && l.before.task != "" {
			task += fmt.Sprintf(remarkMark+"for %q; you reported %q. Change that result now so that it is clearly better, without asking.)", l.before.task, l.before.reply)
		}
		if task += aside; j.goes {
			task += reminder
		}
	}
	l.last, l.stretches = nil, 0
	defer func() {
		if err == nil && reply != "-" {
			first, _, _ := strings.Cut(j.goal, "\n")
			if !isRemark(first) || l.before.task == "" { // a second remark is still about the first request
				l.before.task = clip(first, 300)
			}
			l.before.reply = clip(reply, 300)
		}
		if j.goes { // also after "stop" or an error: "continue" picks it up again
			j.ended = time.Now()
			l.last = j
		}
	}()
	quiet, failed, breathless, nudged, unanswered := 0, 0, 0, 0, 0
	spoken := false // the user said something just before this stretch
	for {
		l.stretches++
		l.World.Begin()
		l.asking.Store(false)
		reply, heard, poked, err := l.stretch(ctx, task, steer, func() bool { return j.goes })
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
		question := err == nil && !more && strings.HasSuffix(reply, "?")
		if turns > 0 || len(heard) > 0 {
			unanswered = 0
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
		case !j.goes:
			return reply, nil
		case reply == "-": // that was not meant for us, so carry on
			wait = 5 * time.Second
		case question && unanswered < 2: // the job does not hang on one misheard word
			unanswered++
			j.asked, note, wait = clip(reply, 300), reply, answerIn
			l.asking.Store(true)
		case j.open && len(heard) == 0 && !spoken && !question: // they said that they would say when
			note, wait = reply, 30*time.Second
		default:
			return reply, nil
		}
		if time.Since(j.began) > l.Max {
			return "I stopped after " + ago(l.Max) + ". So far: " + note + " Say continue to go on.", nil
		}
		if l.Spent != nil {
			if err := l.Spent(); err != nil {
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
		// that happens, the longer until the next look. Being told to look means that it
		// has been too long, for the rest of the job.
		if quiet++; turns > 0 || poked {
			quiet = 0
		}
		if poked {
			nudged++
		}
		happened := ""
		spoken = false
		if wait > 0 && (!poked || yield) {
			if more {
				wait = max(min(wait, 2*minWait), wait>>min(nudged, 3))
			}
			earliest := min(maxWait, max(wait/3, min(wait, minWait)), minWait<<min(quiet, 5))
			if yield || question {
				earliest = wait
			}
			fmt.Fprintf(l.Log, "  ongoing (%s): %s; looking again within %s\n", ago(time.Since(j.began)), note, wait)
			t0 := time.Now()
			changed, said, err := l.pause(ctx, earliest, wait, steer)
			if err != nil {
				return "", err
			}
			switch {
			case said != "" && isNudge(said) && j.asked == "":
				nudged++
				quiet, j.asked = 0, ""
				happened = "The user wants you to look again now."
			case said != "":
				asked := j.asked
				j.hear(said)
				quiet, unanswered, spoken = 0, 0, true
				happened = fmt.Sprintf("The user now says: %s\n", said)
				if asked != "" {
					happened += fmt.Sprintf("You had asked them: %q. ", asked)
				}
				happened += "Do what they say, as part of the job or beside it, and then go on with the job unless they call it off. If it makes no sense here, it was misheard or not meant for you: ignore it."
			case changed:
				happened = fmt.Sprintf("The screen changed after %s.", ago(time.Since(t0)))
			default:
				happened = fmt.Sprintf("The screen did not change for %s.", ago(time.Since(t0)))
			}
		}
		if question && j.asked != "" {
			happened += fmt.Sprintf(" You asked the user %q and they did not answer. Decide it yourself if there is a sensible way and it is not on your ask-first list; otherwise go on with the rest of the job. Do not ask it again.", j.asked)
			j.asked = ""
		}
		task = j.next(happened) + l.takeAsides()
	}
}

// next is the message that sends the hands back to work.
func (j *job) next(happened string) string {
	return Resumed + ", " + ago(time.Since(j.began)) + " in.)\n" + j.String() + "\n\n" + strings.TrimSpace(happened) +
		"\nThe user may have used the computer meanwhile, so make sure you are in the right window. Carry on by yourself, and end with ONGOING <seconds>: <where it stands>, or with DONE: <result> when all of it is finished, cannot go on, or the user called it off."
}

func ago(d time.Duration) string {
	if d < 2*time.Minute {
		return fmt.Sprintf("%.0f seconds", d.Seconds())
	}
	return fmt.Sprintf("%.0f minutes", d.Minutes())
}

// stretch lets the hands work once, noting what the user says to them meanwhile. Being told
// to get on with it does not disturb them in the middle of doing so.
func (l *Long) stretch(ctx context.Context, task string, steer <-chan string, goes func() bool) (reply string, heard []string, poked bool, err error) {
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
				if goes() && isNudge(s) {
					poked = true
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
			return o.reply, heard, poked, o.err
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
type Steady struct{ Hands }

var (
	pending  = regexp.MustCompile(`(?i)\b(waiting (for|until|till)|(hold|holding|wait) (off|on|until|till)|watching (for|until)|standing by|keep(ing)? (watching|checking|waiting|an eye)|i.?ll (wait|watch|keep|continue|press|click|check|carry|go on|guess|try|look)|haven.t (pressed|clicked)|not (pressing|clicking) (it )?yet|until (it|the)\b.*\b(changes|says|appears))`)
	finished = regexp.MustCompile(`(?i)\b((is|are) (over|finished|complete|completed)|say (so|the word|when)|tell me)\b`)
	promised = regexp.MustCompile(`(?i)\bi.?ll keep (watching|checking|looking|trying|monitoring|going|an eye)`)
	isDone   = regexp.MustCompile(`(?s)^\W*DONE\b\W*(.*)$`)
)

func (s Steady) Run(ctx context.Context, task string, steer <-chan string) (string, error) {
	reply, err := s.Hands.Run(ctx, task, steer)
	first, _, _ := strings.Cut(task, "\n")
	settled := func() bool { // nothing to add to what they said
		if m := isDone.FindStringSubmatch(reply); m != nil {
			if reply = m[1]; reply == "" {
				reply = "Done."
			}
			return true
		}
		return reply == "-" || isOngoing(reply) || strings.HasSuffix(strings.TrimSpace(reply), "?")
	}
	if err != nil || settled() {
		return reply, err
	}
	if !strings.HasPrefix(task, Resumed) && !lasting.MatchString(first) {
		if promised.MatchString(reply) && !finished.MatchString(reply) {
			return "ONGOING 15: " + reply, nil
		}
		return reply, nil
	}
	if pending.MatchString(reply) && !finished.MatchString(reply) {
		return "ONGOING 10: " + reply, nil
	}
	before := reply
	reply, err = s.Hands.Run(ctx, "(Check, from swoop itself: is every part of that job finished, or called off by the user? Then reply DONE: <your last reply>. If not, carry on, or reply ONGOING <seconds>: <where it stands>.)", steer)
	if err == nil && !settled() {
		return before, nil
	}
	return reply, err
}
