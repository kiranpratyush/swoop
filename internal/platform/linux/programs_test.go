//go:build linux

package linux

import (
	"os"
	"path/filepath"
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
	got := installed()
	if len(got) != 2 || got[0].ID != "Google Maps" || got[1].ID != "org.x.Files" || got[1].Name != "Nautilus" {
		t.Errorf("installed: %v", got)
	}
}
