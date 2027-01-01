package servers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"swoop/internal/apps"
	"swoop/internal/tool"
)

type none struct{}

// other is a program with tools, some of which behave badly.
func other(calledOff func()) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "other"}, &mcp.ServerOptions{Instructions: os.Getenv("OTHER_SAYS")})
	says := func(t string) *mcp.CallToolResult {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: t}}}
	}
	type greeting struct {
		Name  string `json:"name" jsonschema:"whom to greet"`
		Times int    `json:"times,omitempty"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "greet", Description: "Greets\nsomebody."}, func(_ context.Context, _ *mcp.CallToolRequest, a greeting) (*mcp.CallToolResult, any, error) {
		return says("Hello " + a.Name), nil, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "fail"}, func(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, any, error) {
		return nil, nil, errors.New("the shelf is empty")
	})
	mcp.AddTool(s, &mcp.Tool{Name: "long"}, func(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, any, error) {
		return says(strings.Repeat("word ", 100_000)), nil, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "see"}, func(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, any, error) {
		var b bytes.Buffer
		png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3000, 1000)))
		p := &mcp.ImageContent{Data: b.Bytes(), MIMEType: "image/png"}
		return &mcp.CallToolResult{Content: []mcp.Content{p, p}}, nil, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "hang"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ none) (*mcp.CallToolResult, any, error) {
		<-ctx.Done()
		calledOff()
		return nil, nil, ctx.Err()
	})
	mcp.AddTool(s, &mcp.Tool{Name: "die"}, func(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, any, error) {
		os.Exit(1)
		return nil, nil, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "env"}, func(context.Context, *mcp.CallToolRequest, none) (*mcp.CallToolResult, any, error) {
		return says(os.Getenv("SOME_API_KEY") + "," + os.Getenv("GIVEN")), nil, nil
	})
	s.AddResource(&mcp.Resource{URI: "other://context", Name: "context"}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "other://context", Text: `{"text":"Page 3 of Algebra.","words":["Algebra"]}`}}}, nil
	})
	return s
}

func TestMain(m *testing.M) {
	mark := os.Getenv("OTHER_MARK")
	if mark == "" {
		os.Exit(m.Run())
	}
	note := func(what string) {
		f, _ := os.OpenFile(mark, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		f.WriteString(what + "\n")
		f.Close()
	}
	note("started")
	other(func() { note("called off") }).Run(context.Background(), &mcp.StdioTransport{})
	note("ended")
}

// start is that program, as swoop would start it, and what it has noted so far.
func start(t *testing.T, set Settings) (*Server, tool.Tool, func(string) int) {
	t.Helper()
	mark := filepath.Join(t.TempDir(), "mark")
	set.Command = os.Args[0]
	if set.Env == nil {
		set.Env = map[string]string{}
	}
	set.Env["OTHER_MARK"] = mark
	s, err := New("other", set)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, s.Tools(nil)[0], func(what string) int {
		b, _ := os.ReadFile(mark)
		return strings.Count(string(b), what+"\n")
	}
}

func until(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func do(t tool.Tool, in string) (tool.Result, error) {
	return t.Do(context.Background(), json.RawMessage(in))
}

func TestUsingAServer(t *testing.T) {
	t.Setenv("SOME_API_KEY", "secret")
	s, use, noted := start(t, Settings{Env: map[string]string{"GIVEN": "${SOME_API_KEY}!"}})
	if h := use.Hint(); len(h) > 200 || strings.Count(h, "\n") != 1 {
		t.Errorf("the instructions that are always there: %q", h)
	}
	if noted("started") != 0 {
		t.Error("started before it was needed")
	}
	for _, x := range []struct{ in, want string }{
		{`{"tool":"greet","args":{"name":"Ann"}}`, "Hello Ann"},
		{`{"tool":"greet","args":"{\"name\":\"Ben\"}"}`, "Hello Ben"},
		{`{"tool":"env"}`, ",secret!"}, // only what it was given
	} {
		if r, err := do(use, x.in); err != nil || r.Text != x.want {
			t.Errorf("%s: %q, %v", x.in, r.Text, err)
		}
	}
	// What it is told when something goes wrong for the first time, but not the next.
	_, err := do(use, `{"tool":"great"}`)
	if err == nil || !strings.Contains(err.Error(), `no tool "great"`) || !strings.Contains(err.Error(), "- greet {name (whom to greet), times? (integer)}: Greets somebody.") {
		t.Errorf("unknown tool: %v", err)
	}
	if _, err := do(use, `{"tool":"fail"}`); err == nil || err.Error() != "the shelf is empty" {
		t.Errorf("a tool that fails: %v", err)
	}
	if r, err := do(use, `{}`); err != nil || !strings.Contains(r.Text, "- greet") {
		t.Errorf("asked how: %q, %v", r.Text, err)
	}
	if r, err := do(use, `{"tool":"long"}`); err != nil || len(r.Text) > most+50 {
		t.Errorf("a long answer: %d, %v", len(r.Text), err)
	}
	r, err := do(use, `{"tool":"see"}`)
	if err != nil {
		t.Fatal(err)
	}
	if c, kind, err := image.DecodeConfig(bytes.NewReader(r.Image)); err != nil || kind != "jpeg" || c.Width != wide || !strings.Contains(r.Text, "1 more") {
		t.Errorf("a picture: %s %v %v %q", kind, c, err, r.Text)
	}
	if _, err := do(use, `{"tool":"greet","args":[1]}`); err == nil {
		t.Error("arguments that are none")
	}
	if noted("started") != 1 {
		t.Error("started more than once")
	}
	s.Close()
	if noted("ended") != 1 {
		t.Error("it goes on after swoop has ended")
	}
}

// One that hangs or dies holds up nothing, and is there again the next time.
func TestServerMisbehaves(t *testing.T) {
	s, use, noted := start(t, Settings{Timeout: "300ms"})
	if _, err := do(use, `{"tool":"hang"}`); err == nil || !strings.Contains(err.Error(), "did not answer within") {
		t.Errorf("one that hangs: %v", err)
	}
	until(t, "the server was not told of the timeout", func() bool { return noted("called off") == 1 })
	s.limit = time.Minute
	ctx, stop := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, stop)
	began := time.Now()
	if _, err := use.Do(ctx, json.RawMessage(`{"tool":"hang"}`)); !errors.Is(err, context.Canceled) || time.Since(began) > time.Second {
		t.Errorf("stop: %v after %v", err, time.Since(began))
	}
	until(t, "the server was not told of the stop", func() bool { return noted("called off") == 2 })
	if _, err := do(use, `{"tool":"die"}`); err == nil || !strings.Contains(err.Error(), "may or may not") {
		t.Errorf("one that dies: %v", err)
	}
	until(t, "no way back", func() bool {
		r, err := do(use, `{"tool":"greet","args":{"name":"Ann"}}`)
		return err == nil && r.Text == "Hello Ann"
	})
	if noted("started") != 2 {
		t.Errorf("started %d times", noted("started"))
	}

	missing, _ := New("missing", Settings{Command: "/nowhere/to/be/found", Window: []string{"x"}, Context: "a://b"})
	began = time.Now()
	if _, err := do(missing.Tools(nil)[0], `{"tool":"a"}`); err == nil || !strings.Contains(err.Error(), "missing cannot be reached") {
		t.Errorf("one that is not there: %v", err)
	}
	if missing.Describe(context.Background(), apps.Window{Class: "x"}) != "" || time.Since(began) > time.Second {
		t.Error("one that is not there holds things up")
	}
}

func TestIdleServerIsLetGo(t *testing.T) {
	s, use, noted := start(t, Settings{})
	s.idle = 50 * time.Millisecond
	do(use, `{"tool":"greet","args":{"name":"Ann"}}`)
	until(t, "it stays", func() bool { return noted("ended") == 1 })
	if r, err := do(use, `{"tool":"greet","args":{"name":"Ann"}}`); err != nil || r.Text != "Hello Ann" {
		t.Errorf("afterwards: %q, %v", r.Text, err)
	}
}

func TestDescribe(t *testing.T) {
	ctx := context.Background()
	s, _, noted := start(t, Settings{Window: []string{"other-app"}, Context: "other://context", Guide: "Do it like this."})
	if s.Describe(ctx, apps.Window{Class: "firefox", Title: "News"}) != "" || s.Teach() != "" || noted("started") != 0 {
		t.Error("it is there for other windows")
	}
	w := apps.Window{Class: "Other-App"}
	until(t, "it says nothing", func() bool { return s.Describe(ctx, w) == "Page 3 of Algebra." })
	if got := s.Words(); len(got) != 1 || got[0] != "Algebra" {
		t.Errorf("words: %v", got)
	}
	// A long conversation is not filled with the same explanation.
	n := 0
	for range 3 * forgets {
		s.Start()
		for range 5 {
			if g := s.Teach(); g != "" {
				n++
				if !strings.Contains(g, "Do it like this.") {
					t.Errorf("the guide: %q", g)
				}
			}
		}
	}
	if n != 3 {
		t.Errorf("explained %d times in %d requests", n, 3*forgets)
	}
}

// A server that explains itself is taken at its word, and only what it leaves out is added.
func TestItsOwnInstructions(t *testing.T) {
	_, use, _ := start(t, Settings{Env: map[string]string{"OTHER_SAYS": "Always greet {name} first. Then see_all."}})
	r, err := do(use, `{}`)
	if err != nil || !strings.Contains(r.Text, "Always greet {name} first.") || strings.Contains(r.Text, "\n- greet ") || !strings.Contains(r.Text, "\n- see {") {
		t.Errorf("%q, %v", r.Text, err)
	}
}

func TestAsksFirst(t *testing.T) {
	s, use, _ := start(t, Settings{Allow: []string{"greet"}, Tools: []string{"greet", "fail"}})
	ask := tool.TraitsOf(use).Ask
	for in, want := range map[string]bool{`{}`: false, `{"tool":"greet"}`: false, `{"tool":"fail","args":{"a":1}}`: true} {
		r, err := ask(json.RawMessage(in))
		if err != nil || (r != nil) != want {
			t.Errorf("%s: %+v, %v", in, r, err)
		}
		if r != nil && (r.Check() != nil || !strings.Contains(r.Text, "fail") || !strings.Contains(r.Text, `"a": 1`)) {
			t.Errorf("the user would not see what it is: %+v", r)
		}
	}
	if _, err := do(use, `{"tool":"die"}`); err == nil || !strings.Contains(err.Error(), "no tool") {
		t.Errorf("a tool that was left out: %v", err)
	}
	s.set.Allow = []string{"*"}
	if r, _ := ask(json.RawMessage(`{"tool":"fail"}`)); r != nil {
		t.Error("asks though all are allowed")
	}
}

func TestOverHTTP(t *testing.T) {
	t.Setenv("OTHER_PASS", "open sesame")
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return other(func() {}) }, nil)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer open sesame" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer web.Close()
	s, err := New("web", Settings{URL: web.URL, Headers: map[string]string{"Authorization": "Bearer ${OTHER_PASS}"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if r, err := do(s.Tools(nil)[0], `{"tool":"greet","args":{"name":"Ann"}}`); err != nil || r.Text != "Hello Ann" {
		t.Errorf("%q, %v", r.Text, err)
	}
}

func TestLoad(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	path := filepath.Join(bin, "mcp.json")
	names := func(file string) string {
		if file != "" {
			os.WriteFile(path, []byte(file), 0o600)
		}
		all, err := Load(path)
		if err != nil {
			return "error"
		}
		var out []string
		for _, s := range all {
			out = append(out, s.Name())
		}
		return strings.Join(out, " ")
	}
	if got := names(""); got != "" {
		t.Errorf("nothing is set: %q", got)
	}
	for file, want := range map[string]string{
		`{"mcpServers":{"mail":{"command":"mail-mcp"},"notes":{"url":"http://x"}}}`: "mail notes",
		`{"mcpServers":{"notes":{"command":"a","off":true}}}`:                       "",
		`{"mcpServers":{"mail":{}}}`:                                                "error",
		`{"mcpServers":{"mail":{"command":"a","url":"b"}}}`:                         "error",
		`{"mcpServers":{"My Mail":{"command":"a"}}}`:                                "error",
		`{"mcpServers":`: "error",
	} {
		if got := names(file); got != want {
			t.Errorf("%s: %q, want %q", file, got, want)
		}
	}
	names(`{"mcpServers":{"notes":{"command":"a","timeout":"5m"}}}`)
	if all, _ := Load(path); all[0].limit != 5*time.Minute {
		t.Errorf("%+v", all[0].set)
	}
}

func TestMixedUp(t *testing.T) {
	for in, want := range map[string]string{
		`{"action":"x","tool":"go","args":{"action":"page"}}`:     `go {"action":"page"}`,
		`{"action":"x","args":{"tool":"go","action":"page"}}`:     `go {"action":"page"}`,
		`{"action":"x","tool":"go","value":7}`:                    `go {"value":7}`,
		`{"action":"x","tool":"go","args":"{\"value\":7}"}`:       `go {"value":7}`,
		`{"action":"x","tool":"go","args":{"tool":"saw"}}`:        `go {"tool":"saw"}`, // its own argument
		`{"action":"x","tool":"go","args":{"value":7},"value":8}`: `go {"value":7}`,
		`{"action":"x","args":{"tool":7}}`:                        ` {"tool":7}`,
		`{"action":"x","name":"go","args":{"value":7}}`:           `go {"value":7}`,
		`{"action":"x","tool":"go","name":"Ann"}`:                 `go {"name":"Ann"}`,
		`{"action":"x"}`: ` {}`,
	} {
		if c, err := parse([]byte(in)); err != nil || c.Tool+" "+string(c.Args) != want {
			t.Errorf("%s is %s %s, %v; want %s", in, c.Tool, c.Args, err, want)
		}
	}
	o, use, _ := start(t, Settings{})
	o.taught()
	if _, err := do(use, `{"args":{"name":"Ann"}}`); err == nil || !strings.Contains(err.Error(), "nothing was done") {
		t.Error("a call without a tool went unnoticed", err)
	}
	// However it is written, the user is asked.
	s, _ := New("x", Settings{Command: "x", Allow: []string{"look"}})
	if r, err := s.ask([]byte(`{"args":{"tool":"wipe"}}`)); err != nil || r == nil {
		t.Error("nobody was asked", err)
	}
}
