package main

import (
	"encoding/json"
	"regexp"
	"strings"

	"swoop/internal/speech"
)

var (
	visit = regexp.MustCompile(`^(?:(?:we|they|you|i) )?(?:can )?(?:open|open up|go to|visit|show me|bring up) (?:the )?(?:website |site |page )?(\S+)$`)
	// Only endings that are common for websites and not for files, so that "open user.py"
	// stays what it is.
	domain = regexp.MustCompile(`^(?:https?://)?((?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+(?:com|org|net|edu|gov|io|in|dev|ai|co|app|tv|me|uk|de|fr|eu))/?$`)
	dots   = regexp.MustCompile(` dot `)
)

// site finds the address in "open linkedin dot com". If the second recogniser heard another
// name, it is for a model to say which was meant: a wrong address is somebody else's.
func site(said, alt string) string {
	m := visit.FindStringSubmatch(dots.ReplaceAllString(speech.Clean(said), "."))
	if m == nil {
		return ""
	}
	d := domain.FindStringSubmatch(m[1])
	if d == nil {
		return ""
	}
	if alt != "" {
		name := d[1][:strings.LastIndex(d[1], ".")]
		heard := " " + strings.ReplaceAll(dots.ReplaceAllString(speech.Clean(alt), "."), ".", " ") + " "
		if !strings.Contains(heard, " "+strings.ReplaceAll(name, ".", " ")+" ") {
			return ""
		}
	}
	return "https://" + d[1]
}

// visit opens a website by its address at once.
func (s *session) visit(e event) bool {
	to := site(e.text, e.alt)
	if to == "" {
		return false
	}
	raw, _ := json.Marshal(map[string]any{"action": "open_url", "url": to})
	return s.instant("open "+strings.TrimPrefix(to, "https://"), "open_url", raw)
}
