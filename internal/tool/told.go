package tool

import "strings"

// Told is what a model has been told since it was given something to do. Saying the same
// again at every turn costs time and buries what matters, so it is told only what is new.
type Told []string

// News returns those parts that differ from the last time, one below the other. Each part
// must be in the same place every time.
func (t *Told) News(parts ...string) string {
	last := *t
	*t = parts
	var out []string
	for i, p := range parts {
		p = strings.TrimSpace(p)
		switch {
		case p == "":
		case i >= len(last) || strings.TrimSpace(last[i]) != p:
			out = append(out, p)
		case i == 0: // the main thing, which it may be waiting to see change
			out = append(out, "(What the page or file shows is the same as before.)")
		}
	}
	return strings.Join(out, "\n\n")
}
