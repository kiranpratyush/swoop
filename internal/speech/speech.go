// Package speech strips a transcript down to what was asked. People wrap commands in
// "okay, so, can you, uh"; recognisers add commas. Nothing here changes meaning.
package speech

import (
	"regexp"
	"strings"
)

var (
	marks = regexp.MustCompile(`[,;:.!?…"“”]+(\s|$)`)
	hum   = regexp.MustCompile(`\b(uh+|um+|uhm|hmm+|er|erm|mm+)\b`)
	lead  = regexp.MustCompile(`^(?:(?:can|could|would|will) you|i (?:want|would like|need) (?:you )?to|let's|let us|lets|go ahead and|just|and|then|so|now|yeah|yes|alright|all right|please|okay|ok|hey|cool|sorry|well) `)
	tail  = regexp.MustCompile(` (?:please|now|for me|okay|ok|right now|then)$`)
	gap   = regexp.MustCompile(`\s+`)
	twice = map[string]bool{"the": true, "a": true, "in": true, "my": true, "to": true, "on": true, "is": true, "can": true, "you": true, "it": true}
)

// Clean returns the words that matter, in lower case.
func Clean(s string) string {
	s = marks.ReplaceAllString(strings.ToLower(s), " ")
	s = hum.ReplaceAllString(s, " ")
	ws := strings.Fields(s)
	var out []string
	for i, w := range ws {
		if i > 0 && w == ws[i-1] && twice[w] {
			continue // "in in my"
		}
		out = append(out, w)
	}
	s = gap.ReplaceAllString(strings.Join(out, " "), " ")
	for {
		t := tail.ReplaceAllString(lead.ReplaceAllString(s, ""), "")
		if t == s {
			return s
		}
		s = t
	}
}

const (
	noise  = `uh+|um+|uhm|hmm+|er|mm+|ah+|oh|wow|whoa|cool|nice|great|awesome|perfect|good|thanks|thank you|and|so|the|just|like|well|you know|i mean|sorry|i'm sorry|here we go|there we go|alright|all right|wait what|interesting|got it`
	assent = `okay|ok|yes|yeah|yep|sure|right|go ahead|do it|please`
)

var (
	filler = regexp.MustCompile(`^(?:(?:` + noise + `|` + assent + `)\s*)+$`)
	agrees = regexp.MustCompile(`\b(?:` + assent + `)\b`)
)

// Filler reports words that ask for nothing. After a question, "okay" is an answer.
func Filler(s string, asked bool) bool {
	s = strings.TrimSpace(gap.ReplaceAllString(marks.ReplaceAllString(strings.ToLower(s), " "), " "))
	return s == "" || filler.MatchString(s) && !(asked && agrees.MatchString(s))
}
