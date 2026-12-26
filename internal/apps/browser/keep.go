package browser

import (
	"context"
	"fmt"
	"strings"
)

// Kept entries are what the model pointed at on pages, with their links, so that it can
// write any number of them down without repeating a single one. What to keep, how to get
// to more of it and when it is enough are its decisions; this only remembers.

type entry struct {
	Link string
	Text []string
}

func (e entry) String() string {
	title := e.Text[0]
	if e.Link != "" {
		title = "[" + strings.NewReplacer("[", "(", "]", ")").Replace(title) + "](" + e.Link + ")"
	}
	return strings.Join(append([]string{title}, e.Text[1:]...), " · ")
}

func (b *Browser) keep(ctx context.Context, s string, a input) (string, error) {
	var es []entry
	if err := b.page(ctx, s, fmt.Sprintf("swoop.entries(%d, %t)", a.Ref, a.To != "one"), &es); err != nil {
		return "", err
	}
	known := map[string]bool{}
	for _, e := range b.kept {
		known[e.String()] = true
	}
	from := len(b.kept)
	for _, e := range es {
		if len(e.Text) > 0 && !known[e.String()] {
			known[e.String()] = true
			b.kept = append(b.kept, e)
		}
	}
	if len(b.kept) == from {
		return fmt.Sprintf("Nothing new: all %d of these are kept already. %d kept in all.", len(es), from), nil
	}
	return fmt.Sprintf("%d new, %d kept in all. New ones from: %s\nto: %s", len(b.kept)-from, len(b.kept), clip(b.kept[from].String()), clip(b.kept[len(b.kept)-1].String())), nil
}

func clip(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

// Kept is everything kept, one numbered line each, in Markdown.
func (b *Browser) Kept() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out strings.Builder
	for i, e := range b.kept {
		fmt.Fprintf(&out, "%d. %s\n", i+1, e)
	}
	return strings.TrimSpace(out.String())
}
