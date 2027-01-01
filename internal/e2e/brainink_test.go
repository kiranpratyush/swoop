//go:build linux

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swoop/internal/apps"
	"swoop/internal/apps/code"
)

// Brain Ink, the notebook, shows its lines in VS Code and is shown lines from there.
func TestBrainInk(t *testing.T) {
	w, proj := editor(t)
	dir := filepath.Dir(w.log)
	socks, _ := filepath.Glob(dir + "/swoop-code/*.sock")
	ask := func(q string) (a map[string]any) {
		t.Helper()
		c, err := net.Dial("unix", socks[0])
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(8 * time.Second))
		c.Write([]byte(q + "\n"))
		line, err := bufio.NewReader(c).ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		json.Unmarshal(line, &a)
		return a
	}
	if a := ask(`{"op":"windows"}`); len(a) != 2 || a["folders"].([]any)[0] != proj {
		t.Errorf("windows: %v", a)
	}

	c := code.New()
	c.Dir = dir + "/swoop-code"
	defer c.Close()
	see := func() string { return c.Describe(context.Background(), apps.Window{Class: "code"}) }
	if a := ask(`{"op":"reveal","path":"` + proj + `/main.go","line":11,"last":12}`); a["file"] != "main.go" {
		t.Errorf("reveal: %v", a)
	}
	// swoop hasn't seen the file that was shown for another, so it may not edit it yet.
	if a := ask(`{"op":"edit","from":1,"to":1,"text":"x"}`); !strings.Contains(a["error"].(string), "changed since") {
		t.Errorf("a look by Brain Ink counted as one by swoop: %v", a)
	}
	w.until("the lines", func() bool { return strings.Contains(see(), "Lines 11-12 are selected") })
	ask(`{"op":"reveal","path":"` + proj + `/main.go","line":2,"last":2,"text":["\terr := load()"]}`)
	w.until("the line that moved", func() bool { return strings.Contains(see(), "Cursor at line 12") })
	for _, bad := range []string{"/etc/hostname", proj + "/../events", proj + "/src", proj + "/none.go"} {
		if a := ask(`{"op":"reveal","path":"` + bad + `"}`); a["error"] == nil {
			t.Errorf("%s was shown: %v", bad, a)
		}
	}

	os.Mkdir(dir+"/brain-ink", 0o700)
	l, err := net.Listen("unix", dir+"/brain-ink/code.sock")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan string, 9)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadString('\n')
			got <- line
			c.Write([]byte("{\"ok\":true}\n"))
			c.Close()
		}
	}()
	press := func() string {
		t.Helper()
		k := exec.Command("wtype", "-s", "500", "-M", "ctrl", "-M", "alt", "-k", "j", "-m", "alt", "-m", "ctrl")
		k.Env = w.env
		if b, err := k.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		select {
		case s := <-got:
			return strings.TrimSpace(s)
		case <-time.After(10 * time.Second):
			t.Fatal("Brain Ink was not asked")
			return ""
		}
	}
	if s, want := press(), `{"op":"open","path":"`+proj+`/main.go","line":12,"last":12}`; s != want {
		t.Errorf("asked %s, want %s", s, want)
	}
	// Changed and not saved: what is on the line goes along.
	if _, err := c.Do(context.Background(), json.RawMessage(`{"op":"edit","from_line":1,"text":"// one more"}`)); err != nil {
		t.Fatal(err)
	}
	ask(`{"op":"reveal","path":"` + proj + `/main.go","line":13}`)
	if s := press(); !strings.Contains(s, `"line":13,"last":13,"text":["\terr := load()"]`) {
		t.Errorf("asked %s", s)
	}
}
