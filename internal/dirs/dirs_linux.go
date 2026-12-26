package dirs

import (
	"os"
	"path/filepath"
)

func either(env, home string) string {
	if d := os.Getenv(env); d != "" {
		return d
	}
	return filepath.Join(os.Getenv("HOME"), home)
}

func config() string  { return either("XDG_CONFIG_HOME", ".config") }
func state() string   { return either("XDG_STATE_HOME", ".local/state") }
func data() string    { return either("XDG_DATA_HOME", ".local/share") }
func private() string { return os.Getenv("XDG_RUNTIME_DIR") }

func browsers() (out []string) {
	for _, d := range []string{"BraveSoftware/Brave-Browser", "google-chrome", "chromium", "microsoft-edge"} {
		out = append(out, filepath.Join(config(), d))
	}
	return out
}
