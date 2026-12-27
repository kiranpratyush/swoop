//go:build linux

package linux

import (
	"os"

	"swoop/internal/keys"
	"swoop/internal/platform"
)

// Shortcuts has the compositor run "swoop WORD", which tells this process.
func (l *Linux) Shortcuts(ss []platform.Shortcut, _ func(string)) (map[string]error, func()) {
	failed := map[string]error{}
	me, err := os.Executable()
	if l.hypr == nil {
		err = platform.ErrUnsupported
	}
	if err != nil {
		for _, s := range ss {
			failed[s.Word] = err
		}
		return failed, func() {}
	}
	bind := func(s platform.Shortcut) error { return l.hypr.Bind(s.Keys, "swoop: "+s.Word, me, s.Word) }
	var ours []keys.Combo
	var mine []platform.Shortcut
	for _, s := range ss {
		if err := bind(s); err != nil {
			failed[s.Word] = err
			continue
		}
		ours, mine = append(ours, s.Keys), append(mine, s)
	}
	quit := l.hypr.Reloaded(func() {
		for _, s := range mine {
			bind(s)
		}
	})
	return failed, func() {
		quit()
		for _, k := range ours {
			l.hypr.Unbind(k)
		}
	}
}
