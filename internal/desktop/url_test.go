package desktop

import "testing"

func TestOpenURLRefusesOtherSchemes(t *testing.T) {
	for _, u := range []string{"file:///etc/passwd", "javascript:alert(1)", "example.com", "https://", "--help", "vscode://x/y"} {
		if (&Desktop{}).openURL(u) == nil {
			t.Errorf("opened %q", u)
		}
	}
}
