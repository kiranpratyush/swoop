package dirs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func documents() string {
	home, _ := os.UserHomeDir()
	if b, err := exec.Command("xdg-user-dir", "DOCUMENTS").Output(); err == nil && len(b) > 1 {
		return strings.TrimSpace(string(b))
	}
	return filepath.Join(home, "Documents")
}

func browsers() (out []string) {
	for _, d := range []string{"BraveSoftware/Brave-Browser", "google-chrome", "chromium", "microsoft-edge"} {
		out = append(out, filepath.Join(config(), d))
	}
	return out
}
