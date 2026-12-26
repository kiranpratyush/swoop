package dirs

import (
	"os"
	"path/filepath"
)

func config() string { return os.Getenv("APPDATA") }
func state() string  { return os.Getenv("LOCALAPPDATA") }
func data() string   { return os.Getenv("LOCALAPPDATA") }

func private() string {
	d := filepath.Join(os.Getenv("LOCALAPPDATA"), "swoop", "run")
	os.MkdirAll(d, 0o700)
	return d
}

func browsers() (out []string) {
	for _, d := range []string{`BraveSoftware\Brave-Browser`, `Google\Chrome`, "Chromium", `Microsoft\Edge`} {
		out = append(out, filepath.Join(state(), d, "User Data"))
	}
	return out
}
