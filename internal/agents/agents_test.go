package agents

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestSet(t *testing.T) {
	defer Use()()
	self, _ := os.Executable()
	for _, bad := range []string{"copilot", "Copilot=" + self, "x=", "x=copilot", `x="` + self, "=" + self, "a/b=" + self} {
		if Set(bad) == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	if len(All()) != 0 {
		t.Fatal(All())
	}
	if err := Set(`goose = "` + self + `" acp "two words"`); err != nil {
		t.Fatal(err)
	}
	a, err := Get("goose")
	if err != nil || a.Path != self || !slices.Equal(a.Args, []string{"acp", "two words"}) {
		t.Errorf("%+v %v", a, err)
	}
	c, there := a.Command(t.TempDir(), "--x")
	if c.Dir != there || !slices.Equal(c.Args[1:], []string{"acp", "two words", "--x"}) {
		t.Errorf("%q in %s", c.Args, c.Dir)
	}
	Set("goose=~/nowhere")
	home, _ := os.UserHomeDir()
	if _, err := Get("goose"); len(All()) != 1 || err == nil || !strings.Contains(err.Error(), filepath.Join(home, "nowhere")) {
		t.Error("the last one counts, and is said to be missing:", err)
	}
	if _, err := Get("claude"); err == nil || !strings.Contains(err.Error(), "agent.claude") {
		t.Error(err)
	}
	if err := Set("c=wsl: ~/bin/claude"); (err == nil) != (runtime.GOOS == "windows") {
		t.Error(err)
	}
	if err := Set("c=wsl: claude"); err == nil {
		t.Error("not a full path")
	}
}

func TestInside(t *testing.T) {
	for in, want := range map[string]string{
		`\\wsl.localhost\Ubuntu\home\me\x y`: "Ubuntu /home/me/x y",
		`\\wsl$\Debian`:                      "Debian /",
		`//wsl.localhost/Ubuntu/home`:        "Ubuntu /home",
		`C:\Users\me`:                        " /mnt/c/Users/me",
		`d:\`:                                " /mnt/d",
		`/home/me`:                           " /home/me",
	} {
		if d, p := Inside(in); d+" "+p != want {
			t.Errorf("%s: %q %q", in, d, p)
		}
	}
	c, there := Agent{Path: "~/bin/claude", WSL: true, Args: []string{"a"}}.Command(`\\wsl.localhost\Ubuntu\src`, `say "hi"`)
	if s := strings.Join(c.Args, "|"); there != "/src" || c.Dir != "" || !strings.HasPrefix(s, "wsl.exe|-d|Ubuntu|--cd|/src|-e|bash|-lc|") || !strings.HasSuffix(s, `|~/bin/claude|a|say "hi"`) {
		t.Error(s, there)
	}
}

func TestOutside(t *testing.T) {
	home := `\\wsl.localhost\Ubuntu\home\me`
	for in, want := range map[string]string{"/home/me/shop": `\\wsl.localhost\Ubuntu\home\me\shop`, "/srv/": `\\wsl.localhost\Ubuntu\srv`, "/mnt/c/Users/me": `C:\Users\me`, "/mnt/d": `D:\`, "/mnt/d/": `D:\`} {
		if got := Outside(home, in); got != want {
			t.Errorf("%s: %s", in, got)
		}
		if _, there := Inside(want); there != strings.TrimSuffix(in, "/") {
			t.Errorf("and back: %s", there)
		}
	}
}
