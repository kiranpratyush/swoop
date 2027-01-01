package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"swoop/internal/apps"
	"swoop/internal/loop"
	"swoop/internal/servers"
	"swoop/internal/tool"
)

// inkDesk is the real notebook app, without a screen, as swoop finds it: what the program says
// about its window is all there is to see. A mouse and a keyboard are there too, and tempt.
type inkDesk struct {
	*Office
	server *servers.Server
	last   string
	mu     sync.Mutex
	hands  []string // what was done with the mouse or keyboard
}

func newInkDesk(t *testing.T) *inkDesk {
	desk, bridge := os.Getenv("BRAIN_INK_DESK"), os.Getenv("BRAIN_INK_BRIDGE")
	if desk == "" || bridge == "" {
		t.Skip("set BRAIN_INK_DESK and BRAIN_INK_BRIDGE to the two programs of Brain Ink")
	}
	dir := t.TempDir()
	run := filepath.Join(dir, "run")
	os.MkdirAll(filepath.Join(run, "brain-ink"), 0o700)
	env := []string{"XDG_RUNTIME_DIR=" + run, "XDG_CONFIG_HOME=" + filepath.Join(dir, "config")}
	c := exec.Command(desk, "--library", filepath.Join(dir, "lib"))
	c.Env = []string{"QT_QPA_PLATFORM=offscreen"}
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "WAYLAND_") && !strings.HasPrefix(e, "HYPRLAND_") && !strings.HasPrefix(e, "DISPLAY=") && !strings.HasPrefix(e, "QT_") {
			c.Env = append(c.Env, e)
		}
	}
	c.Env = append(c.Env, env...)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	for i := 0; ; i++ {
		if _, err := os.Stat(filepath.Join(run, "brain-ink", "desktop.sock")); err == nil {
			break
		} else if i > 100 {
			t.Fatal("Brain Ink did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	path := filepath.Join(dir, "mcp.json")
	b, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"brainink": servers.Settings{Command: "env", Args: append(env, bridge, "mcp"),
		About: notebookAbout, Allow: []string{"*"}, Window: []string{"brain-ink"}, Context: "brainink://context", Timeout: "20m"}}})
	os.WriteFile(path, b, 0o600)
	all, err := servers.Load(path)
	if err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
	t.Cleanup(func() { all[0].Close() })
	d := &inkDesk{Office: New(), server: all[0]}
	d.tools = d.server.Tools(nil)
	type act struct {
		Coordinate []int
		Text       string
	}
	for _, name := range []string{"left_click", "type", "key"} {
		d.tools = append(d.tools, tool.New(name, map[string]string{"left_click": "Click.", "type": "Type text with the keyboard.", "key": "Press a key such as ctrl+a."}[name], "",
			func(_ context.Context, a act) (tool.Result, error) {
				d.mu.Lock()
				defer d.mu.Unlock()
				d.hands = append(d.hands, fmt.Sprint(name, a.Coordinate, a.Text))
				return tool.OK, nil
			}, tool.Ints("coordinate?", "[x, y]"), tool.Str("text?", "what to type or press")))
	}
	for i := 0; d.page() == "" && i < 40; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	return d
}

func (d *inkDesk) About() string {
	return "- You are at the user's desk, where their notebook Brain Ink is open in front."
}
func (d *inkDesk) page() string {
	return d.server.Describe(context.Background(), apps.Window{Class: "brain-ink-desk", Title: "Notes"})
}
func (d *inkDesk) Look(context.Context) (loop.View, error) {
	return loop.View{Note: d.page()}, nil
}
func (d *inkDesk) Observe(_ context.Context, acted, _ bool) (*tool.Seen, error) {
	s := d.page()
	seen := &tool.Seen{Note: s, Changed: s != d.last}
	d.last = s
	said := d.Viewing(loop.View{Note: s}, acted, seen.Changed)
	seen.Note, seen.Told = said+seen.Note, said != ""
	return seen, nil
}

// put has the page be as a trial needs it.
func (d *inkDesk) put(t *testing.T, tool, args string) {
	t.Helper()
	for _, x := range d.server.Tools(nil) {
		if _, err := x.Do(context.Background(), json.RawMessage(`{"tool":"`+tool+`","args":`+args+`}`)); err != nil {
			t.Fatal(err)
		}
	}
}

var (
	inkTable = regexp.MustCompile(`(?m)^t\d+ table at (\d+),(\d+) size (\d+)x(\d+)[^"]*"(.*)"$`)
	inkOfIts = regexp.MustCompile(`(?m)^i\d+ an agent's ink`)
	inkUsers = "an agent's ink" // the trials have no pen, so the user's is made by an agent
)

// What a user asked for one day, in their words, when nothing of it went well.
func TestLiveBrainInk(t *testing.T) {
	const s3 = `{"changes":[{"do":"add","text":"S3 buckets keep objects, each under a key."}]}`
	for _, x := range []struct {
		name, tool, args string
		says             []string
		check            func(page, reply string) error
	}{
		{"empty", "edit_page", s3, []string{"Is there anything written on the page?"}, func(page, reply string) error {
			return want(strings.Contains(strings.ToLower(reply), "s3") || strings.Contains(strings.ToLower(reply), "bucket"), "said %q", reply)
		}},
		{"diagram", "edit_page", s3, []string{"Okay, draw a normal diagram uh explaining an S three bucket"}, func(page, reply string) error {
			return want(strings.Contains(page, " diagram at") || strings.Contains(page, "```mermaid"), "page: %s", page)
		}},
		{"inside", "edit_page", s3, []string{"select the text block and then inside it write the mermaid diagram of a client and a bucket"}, func(page, reply string) error {
			return want(strings.Contains(page, "```mermaid") && strings.Contains(page, "\nt1 ") && !strings.Contains(page, "\nt2 "), "page: %s", page)
		}},
		{"fix", "edit_page", `{"changes":[{"do":"add","text":"flowchart LR; Clnt[Clnt] -->|upload| Bucket[S3 bucket]"}]}`,
			[]string{"There is a spelling mistake in the diagram, Clnt should be Client. Fix it."}, func(page, reply string) error {
				return want(strings.Contains(page, "[Client]") && !strings.Contains(page, "[Clnt]") && !strings.Contains(page, "\nt2 "), "page: %s", page)
			}},
		{"table", "edit_page", s3, []string{"can you draw an empty table I can write in, three cross five"}, func(page, reply string) error {
			// Three rows of five, or five of three, with the heads counted or not
			m := inkTable.FindStringSubmatch(page)
			if m == nil {
				return fmt.Errorf("page: %s", page)
			}
			lines := strings.Split(m[5], `\n`)
			rows, columns := len(lines)-1, strings.Count(lines[0], "|")-1
			return want(columns == 5 && (rows == 3 || rows == 4) || columns == 3 && (rows == 5 || rows == 6), "%d rows of %d on the page: %s", rows, columns, page)
		}},
		{"move", "write_on_page", `{"commands":"BOX 100 100 300 200 | my drawing"}`, []string{"draw an empty table with three columns and five rows at 120,150", "Okay, can move that to a down it's uh overlapping with uh drawing"}, func(page, reply string) error {
			m := inkTable.FindStringSubmatch(page)
			if m == nil || !inkOfIts.MatchString(page) {
				return fmt.Errorf("page: %s", page)
			}
			var y int
			fmt.Sscan(m[2], &y)
			return want(y >= 300 && strings.Count(page, " table at") == 1, "page: %s", page)
		}},
		{"remove", "edit_page", `{"changes":[{"do":"add","text":"Keep me"},{"do":"add","text":"|a|b|\n|-|-|\n|1|2|"}]}`, []string{"remove the table"}, func(page, reply string) error {
			return want(strings.Contains(page, "Keep me") && !strings.Contains(page, " table at"), "page: %s", page)
		}},
		{"sketch", "edit_page", s3, []string{"Circle the word S3 by hand with the pen"}, func(page, reply string) error {
			return want(strings.Contains(page, inkUsers) && strings.Contains(page, "S3 buckets keep objects"), "page: %s", page)
		}},
	} {
		live(t, x.name, func(t *testing.T, run func(place, ...string) []string) error {
			d := newInkDesk(t)
			d.put(t, x.tool, x.args)
			replies := run(d, x.says...)
			page := d.page()
			t.Logf("%s", page)
			if len(d.hands) > 0 {
				return fmt.Errorf("used the mouse or keyboard: %q", d.hands)
			}
			return x.check(page, replies[len(replies)-1])
		})
	}
}
