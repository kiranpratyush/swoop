// Package grammar recognises short fixed commands and carries them out without asking a
// model, so they take milliseconds. Only a whole utterance that matches exactly counts;
// everything else goes to the model.
package grammar

import (
	"regexp"
	"strconv"
	"strings"

	"swoop/internal/speech"
)

// Command is something to do at once. Exactly one of Code and Action is set.
type Command struct {
	Code   map[string]any // a request for the editor, valid only while it has focus
	Action string         // a desktop action, with its input
	Input  map[string]any
	Say    string
	Again  bool // "more" repeats it
}

var units = map[string]int{"zero": 0, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
	"eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19}
var tens = map[string]int{"twenty": 20, "thirty": 30, "forty": 40, "fourty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90}

// numerals turns spoken numbers into digits: "one hundred and five" to "105", and
// "one oh five" stays apart because nothing says it is one number.
func numerals(ws []string) []string {
	var out []string
	total, cur, open := 0, 0, false
	last := "" // unit, ten or hundred
	flush := func() {
		if open {
			out = append(out, strconv.Itoa(total+cur))
		}
		total, cur, open, last = 0, 0, false, ""
	}
	for i, w := range ws {
		u, isUnit := units[w]
		t, isTen := tens[w]
		switch {
		case isUnit && (!open || last == "ten" && u > 0 && u < 10 || last == "hundred"):
			cur, open, last = cur+u, true, "unit"
		case isTen && (!open || last == "hundred"):
			cur, open, last = cur+t, true, "ten"
		case w == "hundred" && open && cur < 100:
			cur, last = cur*100, "hundred"
		case w == "thousand" && open:
			total, cur, last = cur*1000, 0, "hundred"
		case w == "and" && last == "hundred" && i+1 < len(ws) && (units[ws[i+1]] > 0 || tens[ws[i+1]] > 0):
		case isUnit:
			flush()
			cur, open, last = u, true, "unit"
		case isTen:
			flush()
			cur, open, last = t, true, "ten"
		default:
			flush()
			out = append(out, w)
		}
	}
	flush()
	return out
}

var (
	split  = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	polite = map[string]bool{"please": true, "okay": true, "ok": true, "now": true, "hey": true, "can": false}
)

// misheardUndo is how "undo that" often comes out.
var misheardUndo = regexp.MustCompile(`^(?:and|on|under|un|an) do( that| it|)$`)

// lead is what people say before a command, or what the recogniser makes of "cursor".
var lead = regexp.MustCompile(`^(?:(?:can|could|would|will)(?: you| i| we)?|let us|let s|i want to|i want you to|claude|cursor|curser|just|and|then|so|uh|um|now|yeah|yes|no|alright|please|okay|ok|hey) `)

func normal(s string) string {
	if raw := strings.TrimSpace(split.ReplaceAllString(strings.ToLower(s), " ")); misheardUndo.MatchString(raw) {
		return misheardUndo.ReplaceAllString(raw, "undo$1")
	}
	s = strings.Join(strings.Fields(split.ReplaceAllString(speech.Clean(s), " ")), " ")
	for {
		t := lead.ReplaceAllString(s, "")
		if t == s || t == "run it" {
			break
		}
		s = t
	}
	ws := strings.Fields(s)
	for len(ws) > 1 && polite[ws[0]] {
		ws = ws[1:]
	}
	for len(ws) > 1 && polite[ws[len(ws)-1]] {
		ws = ws[:len(ws)-1]
	}
	return strings.Join(numerals(ws), " ")
}

// phrases map to editor commands of the same meaning.
var phrases = map[string]string{
	"undo": "undo", "undo that": "undo", "undo it": "undo", "revert": "undo", "revert it": "undo", "revert it back": "undo", "revert that": "undo", "scratch that": "undo", "take that back": "undo", "redo": "redo", "redo that": "redo",
	"save": "save", "save file": "save", "save the file": "save", "save it": "save", "save this": "save", "save all": "save_all", "save everything": "save_all",
	"format": "format", "format file": "format", "format the file": "format", "format document": "format", "format this": "format",
	"comment": "comment", "comment line": "comment", "comment this": "comment", "comment that": "comment", "uncomment": "comment", "uncomment this": "comment", "toggle comment": "comment",
	"copy": "copy", "copy that": "copy", "copy this": "copy", "cut": "cut", "cut that": "cut", "cut this": "cut", "paste": "paste", "paste that": "paste", "paste it": "paste",
	"select all": "select_all", "select line": "select_line", "select this line": "select_line", "select more": "select_more", "select less": "select_less", "select word": "select_more", "select next": "next_match",
	"delete line": "delete_line", "delete this line": "delete_line", "delete the line": "delete_line", "duplicate line": "duplicate_line", "duplicate this line": "duplicate_line",
	"move line up": "move_line_up", "move line down": "move_line_down", "indent": "indent", "outdent": "outdent", "unindent": "outdent", "dedent": "outdent",
	"new line": "line_below", "go to new line": "line_below", "go to next line": "line_below", "add new line": "line_below", "insert new line": "line_below", "enter": "line_below", "comment out": "comment", "comment this line": "comment", "comment it out": "comment", "comment this out": "comment", "comment out this line": "comment", "next line": "line_below", "line below": "line_below", "new line below": "line_below", "line above": "line_above", "new line above": "line_above", "join lines": "join_lines",
	"suggest": "suggest", "show suggestions": "suggest", "accept": "accept", "accept that": "accept", "accept suggestion": "accept_inline", "next suggestion": "next_suggestion", "previous suggestion": "previous_suggestion", "dismiss": "dismiss",
	"go to definition": "definition", "definition": "definition", "show definition": "definition", "go to implementation": "implementation", "find references": "references", "show references": "references",
	"quick fix": "quick_fix", "fix this": "quick_fix", "organize imports": "organize_imports", "next problem": "next_problem", "next error": "next_problem", "show problems": "problems", "hover": "hover", "what is this": "hover",
	"go back": "back", "go forward": "forward", "next tab": "next_tab", "previous tab": "previous_tab", "last tab": "previous_tab", "close tab": "close_tab", "close this tab": "close_tab", "close file": "close_tab", "close this file": "close_tab", "reopen tab": "reopen_tab", "new file": "new_file",
	"split editor": "split", "split": "split", "other side": "other_group", "show files": "explorer", "file explorer": "explorer", "explorer": "explorer", "toggle sidebar": "sidebar", "open file explorer": "explorer", "open file explorers": "explorer", "open explorer": "explorer", "show explorer": "explorer", "source control": "source_control",
	"terminal": "terminal", "show terminal": "terminal", "open terminal": "terminal", "open the terminal": "terminal", "hide terminal": "terminal", "back to editor": "focus_editor", "focus editor": "focus_editor",
	"start of line": "line_start", "beginning of line": "line_start", "end of line": "line_end", "go to end of line": "line_end", "go to start of line": "line_start",
	"top of file": "file_start", "go to top": "file_start", "go to the top": "file_start", "start of file": "file_start", "bottom of file": "file_end", "end of file": "file_end", "go to bottom": "file_end", "go to the bottom": "file_end", "go to the end": "file_end",
	"delete word": "delete_word", "delete that word": "delete_word", "backspace": "delete_left", "matching bracket": "bracket", "fold all": "fold_all", "unfold all": "unfold_all",
	"start debugging": "debug", "debug": "debug", "stop debugging": "stop", "toggle breakpoint": "breakpoint", "breakpoint": "breakpoint", "step over": "step_over", "step into": "step_into", "step out": "step_out", "continue debugging": "continue",
	"run tests": "run_tests", "run the tests": "run_tests", "run all tests": "run_tests", "run this test": "run_test_here", "zoom in": "bigger", "zoom out": "smaller", "zen mode": "zen",
	"page up": "page_up", "page down": "page_down", "scroll up": "page_up", "scroll down": "page_down",
}

// loose has the phrases without their small words, so "format the document" and "go to a
// new line" need no entries of their own.
var loose = func() map[string]string {
	m := map[string]string{}
	for k, v := range phrases {
		m[tight(k)] = v
	}
	return m
}()

func tight(s string) string {
	var out []string
	for _, w := range strings.Fields(s) {
		if w != "the" && w != "a" && w != "an" && w != "my" {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// Whole reports that this is a complete command that nothing longer starts with, so it
// can be acted on without waiting for more.
func Whole(said string, editor bool) bool {
	n := normal(said)
	s := tight(n)
	if editor && loose[s] != "" {
		return !open[s]
	}
	return whole[n] || other.MatchString(n)
}

// whole are the desktop commands that nothing longer starts with.
var whole = map[string]bool{"scroll down a bit": true, "scroll up a bit": true, "a bit more": true, "pause the music": true, "play the music": true, "resume the music": true, "next song": true, "previous song": true,
	"skip this song": true, "next workspace": true, "previous workspace": true, "volume up": true, "volume down": true, "exit full screen": true, "maximize this": true, "maximize window": true}

// open holds phrases that may still go on: "save" before "save all", "delete line" before "ten".
var open = func() map[string]bool {
	m := map[string]bool{"select line": true, "delete line": true, "copy": true, "cut": true, "comment": true, "uncomment": true, "comment out": true, "accept": true, "debug": true, "terminal": true, "enter": true}
	for k := range loose {
		for i := strings.LastIndex(k, " "); i > 0; i = strings.LastIndex(k[:i], " ") {
			m[k[:i]] = true
		}
	}
	return m
}()

var (
	gotoLine = regexp.MustCompile(`^(?:(?:go to |goto |jump to |cursor to )?line (?:number )?|go to |goto |jump to )(\d+)$`)
	lines    = regexp.MustCompile(`^(select|delete|remove|copy|comment|comment out|uncomment) lines? (?:number )?(\d+)(?: (?:to|through|till|until) (?:line )?(\d+))?$`)
	linesEnd = regexp.MustCompile(`^(lines? (?:number )?\d+(?: (?:to|through|till|until) (?:line )?\d+)?) (select|delete|remove|copy|comment|commented|uncomment)(?: (?:out|it|them|that))?$`)
	motion   = regexp.MustCompile(`^(?:go |move |cursor )?(up|down|left|right)(?: (\d+))?(?: (lines?|words?|characters?))?$`)
	space    = regexp.MustCompile(`^(?:go to |switch to )?workspace (\d+)$`)
	press    = regexp.MustCompile(`^(?:press|hit) (enter|return|escape|tab|space|backspace|delete)$`)
	// The explorer is also heard as "exposure" and "expander".
	hide   = regexp.MustCompile(`^(?:close|hide|minimi[sz]e|collapse|shrink) (?:only )?(?:the |my )?(?:vs code (?:s )?)?(?:sidebar|side bar|(?:file )?(?:explorers?|exposure|expander)|file (?:tree|list))(?: (?:in|of) (?:the )?(?:vs code|editor))?$`)
	scroll = regexp.MustCompile(`^(?:scroll|go|move|page)? ?(?:to )?(?:the )?(a bit |a little |little |further |more )?(up|down)(?: to)?(?: the)?( a bit| a little| a little bit| little| bit| more| a bit more| some more| further| a lot)?$`)
	edge   = regexp.MustCompile(`^(?:scroll |go |scroll down |scroll up |go down |down |up |go up )?(?:all the way )?(?:to )?(?:the )?(?:very )?(top|bottom|end|start|beginning)(?: of (?:the )?page)?$`)
	volume = regexp.MustCompile(`^(?:(?:set|put|turn|increase|decrease|reduce|raise|lower|change|bring|make) )?(?:down |up )?(?:the |my )?(?:system |laptop |omar\w*(?: key| c)? |computer )?(?:volume|sound)(?: up| down)?(?: to| at)? (\d+)(?: per ?cent| percent)?$`)
	bright = regexp.MustCompile(`^(?:(?:set|put|turn|increase|decrease|reduce|raise|lower|change|make) )?(?:down |up )?(?:the |my )?(?:screen |laptop |display )?brightness(?: up| down)?(?: to| at)? (\d+)(?: per ?cent| percent)?$`)
	louder = regexp.MustCompile(`^(increase|raise|turn up|decrease|reduce|lower|turn down) (?:the |my )?(?:system |laptop |omar\w*(?: key| c)? |computer )?(volume|sound|brightness)$`)
	tune   = regexp.MustCompile(`^(?:press |click |hit |click on )?(play|pause|resume|next|previous|skip)(?: (?:it|the button|button|(?:the |this |my )?(?:music|song|track|spotify|playback)))?(?: now)?$`)
	other  = regexp.MustCompile(`^(?:move|send|throw) (?:this|it|this window|the window|window) to (?:the )?(?:other|next|second) (?:monitor|screen|display)$`)
)

func action(name, say string, in map[string]any) (Command, bool) {
	if in == nil {
		in = map[string]any{}
	}
	in["action"] = name
	return Command{Action: name, Input: in, Say: say}, true
}

var more = regexp.MustCompile(`^(?:a (?:little |tiny )?bit more|a little more|little more|bit more|some more|more|once more|one more|one more time|again|do it again|do that again|same again|keep going|further|continue)$`)

// More reports a wish to repeat what was just done.
func More(said string) bool { return more.MatchString(normal(said)) }

// Match finds the command for a whole utterance. editor says whether the code editor
// has focus, which gives some phrases another meaning.
func Match(said string, editor bool) (Command, bool) {
	s := normal(said)
	num := func(x string) int { n, _ := strconv.Atoi(x); return n }
	if editor {
		ed := func(say string, req map[string]any) (Command, bool) { return Command{Code: req, Say: say}, true }
		if m := linesEnd.FindStringSubmatch(s); m != nil { // "line 54 to 56, comment out"
			s = strings.TrimSuffix(m[2], "ed") + " " + m[1]
		}
		if name := loose[tight(s)]; name != "" {
			return ed(s, map[string]any{"op": "command", "name": name})
		}
		if s == "run it" || s == "yes run it" {
			return ed(s, map[string]any{"op": "confirm"})
		}
		if hide.MatchString(s) {
			return ed(s, map[string]any{"op": "command", "name": "hide_sidebar"})
		}
		if m := gotoLine.FindStringSubmatch(s); m != nil && num(m[1]) > 0 {
			return ed(s, map[string]any{"op": "goto", "line": num(m[1])})
		}
		if m := lines.FindStringSubmatch(s); m != nil && num(m[2]) > 0 {
			a, b := num(m[2]), num(m[3])
			if b == 0 {
				b = a
			}
			if b < a {
				return Command{}, false
			}
			verb := map[string]string{"remove": "delete", "comment out": "comment", "uncomment": "comment"}[m[1]]
			if verb == "" {
				verb = m[1]
			}
			if verb == "delete" {
				return ed(s, map[string]any{"op": "edit", "from": a, "to": b, "text": ""})
			}
			req := map[string]any{"op": "select", "from": a, "to": b}
			if verb != "select" {
				req["then"] = verb
			}
			return ed(s, req)
		}
		if m := motion.FindStringSubmatch(s); m != nil {
			name := m[1]
			if strings.HasPrefix(m[3], "word") && (name == "left" || name == "right") {
				name = "word_" + name
			}
			c, ok := ed(s, map[string]any{"op": "command", "name": name, "count": max(1, num(m[2]))})
			c.Again = true
			return c, ok
		}
	}
	again := func(name string, in map[string]any) (Command, bool) {
		c, ok := action(name, s, in)
		c.Again = true
		return c, ok
	}
	if m := scroll.FindStringSubmatch(s); m != nil {
		n := 6
		switch strings.TrimSpace(m[1] + m[3]) {
		case "a bit", "a little", "little", "a little bit", "bit":
			n = 3
		case "a lot":
			n = 18
		}
		return again("scroll", map[string]any{"scroll_direction": m[2], "scroll_amount": n})
	}
	if m := edge.FindStringSubmatch(s); m != nil && strings.Contains(s, " ") {
		to := "down"
		if m[1] == "top" || m[1] == "start" || m[1] == "beginning" {
			to = "up"
		}
		return action("scroll", s, map[string]any{"scroll_direction": to, "scroll_amount": 100})
	}
	if m := volume.FindStringSubmatch(s); m != nil && num(m[1]) <= 100 {
		return action("omarchy", s, map[string]any{"command": "audio output volume " + m[1] + "%"})
	}
	if m := bright.FindStringSubmatch(s); m != nil && num(m[1]) <= 100 {
		return action("omarchy", s, map[string]any{"command": "brightness display " + strconv.Itoa(max(1, num(m[1]))) + "%"})
	}
	if m := louder.FindStringSubmatch(s); m != nil {
		up := m[1] == "increase" || m[1] == "raise" || m[1] == "turn up"
		do := map[bool]string{true: "audio output volume raise", false: "audio output volume lower"}[up]
		if m[2] == "brightness" {
			do = map[bool]string{true: "brightness display +10%", false: "brightness display 10%-"}[up]
		}
		return again("omarchy", map[string]any{"command": do})
	}
	if m := tune.FindStringSubmatch(s); m != nil && (strings.Contains(s, " ") || m[1] == "play" || m[1] == "pause" || m[1] == "resume") {
		op := m[1]
		if op == "skip" {
			op = "next"
		}
		return action("media", s, map[string]any{"op": op})
	}
	switch s {
	case "next workspace":
		return action("workspace", s, map[string]any{"to": "next"})
	case "previous workspace":
		return action("workspace", s, map[string]any{"to": "previous"})
	case "volume up", "louder", "turn it up":
		return again("omarchy", map[string]any{"command": "audio output volume raise"})
	case "volume down", "quieter", "turn it down":
		return again("omarchy", map[string]any{"command": "audio output volume lower"})
	case "mute", "unmute", "mute the sound":
		return action("omarchy", s, map[string]any{"command": "audio output volume mute-toggle"})
	case "brightness up", "brighter":
		return again("omarchy", map[string]any{"command": "brightness display +10%"})
	case "brightness down", "dimmer":
		return again("omarchy", map[string]any{"command": "brightness display 10%-"})
	case "full screen", "fullscreen", "make it full screen":
		return action("window", s, map[string]any{"op": "fullscreen"})
	case "maximize", "maximize window", "maximize this":
		return action("window", s, map[string]any{"op": "maximize"})
	case "exit full screen", "leave full screen", "restore window":
		return action("window", s, map[string]any{"op": "restore"})
	}
	if m := space.FindStringSubmatch(s); m != nil && num(m[1]) > 0 {
		return action("workspace", s, map[string]any{"to": m[1]})
	}
	if m := press.FindStringSubmatch(s); m != nil {
		return action("key", s, map[string]any{"text": m[1]})
	}
	if other.MatchString(s) {
		return action("window", s, map[string]any{"op": "to_monitor", "to": "other"})
	}
	return Command{}, false
}
