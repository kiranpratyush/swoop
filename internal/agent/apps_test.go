package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstalledApps(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_DATA_DIRS", dir+"/none")
	os.Mkdir(dir+"/applications", 0o700)
	for f, body := range map[string]string{
		"Google Maps":   "[Desktop Entry]\nName=Google Maps\n[Desktop Action x]\nName=Other",
		"org.x.Files":   "[Desktop Entry]\nName=Nautilus\n",
		"hidden.helper": "[Desktop Entry]\nName=Helper\nNoDisplay=true\n",
	} {
		os.WriteFile(filepath.Join(dir, "applications", f+".desktop"), []byte(body), 0o600)
	}
	if got := AppList(); !strings.HasSuffix(got, ": Google Maps, org.x.Files (Nautilus).") {
		t.Errorf("list %q", got)
	}
	if launch("hidden.helper") == nil || launch("rm") == nil {
		t.Error("launched something that is not an app")
	}
}

func TestOpenURLRefusesOtherSchemes(t *testing.T) {
	for _, u := range []string{"file:///etc/passwd", "javascript:alert(1)", "example.com", "https://", "--help", "vscode://x/y"} {
		if openURL(u) == nil {
			t.Errorf("opened %q", u)
		}
	}
}
