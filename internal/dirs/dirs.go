// Package dirs says where a system wants programs to keep their files.
package dirs

import (
	"os"
	"path/filepath"
)

// Config is for settings, State for what swoop remembers, Data for models. Each is the
// directory shared by all programs of this user.
func Config() string { return config() }
func State() string  { return state() }
func Data() string   { return data() }

// Documents is where the user keeps their own files.
func Documents() string { return documents() }

// Around is where else files end up that somebody made or was sent.
func Around() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{Documents(), filepath.Join(home, "Downloads"), filepath.Join(home, "Desktop")}
}

// Private is for files that no other user may see and that need not last.
func Private() string { return private() }

// Browsers are the profile directories of the browsers that swoop can talk to.
func Browsers() []string { return browsers() }
