package servers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/image/draw"

	"swoop/internal/apps"
	"swoop/internal/plugin"
	"swoop/internal/tool"
)

// Server is a plugin with a single tool, which passes everything on. One tool rather than
// all of the server's own keeps the instructions short and the same from start to end, so
// that they stay cached, and keeps what strangers call their arguments out of swoop's.
type Server struct {
	name  string
	set   Settings
	limit time.Duration
	idle  time.Duration

	mu    sync.Mutex
	link  *link
	busy  int
	quiet *time.Timer
	words []string
	// What has been explained is not explained again until it may be forgotten.
	requests, told int
}

var (
	_ plugin.Plugin  = (*Server)(nil)
	_ plugin.Reader  = (*Server)(nil)
	_ plugin.Teacher = (*Server)(nil)
	_ plugin.Starter = (*Server)(nil)
)

const (
	forgets = 12   // requests after which a model may have lost what it was told
	most    = 8000 // characters of a result that a model gets to see
	wide    = 1568 // pixels of a picture's longer side; models see no more
	glance  = 250 * time.Millisecond
)

func (s *Server) Name() string  { return s.name }
func (s *Server) Private() bool { return false }

func (s *Server) Words() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.words)
}

type call struct {
	Tool string          `json:"tool"`
	Args json.RawMessage `json:"args"`
}

func parse(raw json.RawMessage) (call, error) {
	var c call
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, err
	}
	var s string
	if json.Unmarshal(c.Args, &s) == nil { // some models write JSON in a string
		c.Args = json.RawMessage(s)
	}
	if c.Args = bytes.TrimSpace(c.Args); len(c.Args) == 0 || string(c.Args) == "null" {
		c.Args = json.RawMessage("{}")
	}
	if !json.Valid(c.Args) || c.Args[0] != '{' {
		return c, errors.New("args must be an object with the arguments of the tool")
	}
	return c.sorted(raw), nil
}

// sorted puts right what fast models mix up: the name of the tool among its arguments, or
// the arguments beside it.
func (c call) sorted(raw json.RawMessage) call {
	var in, beside map[string]json.RawMessage
	json.Unmarshal(c.Args, &in)
	json.Unmarshal(raw, &beside)
	changed := false
	if c.Tool == "" && json.Unmarshal(in["tool"], &c.Tool) == nil && c.Tool != "" {
		delete(in, "tool")
		changed = true
	}
	if c.Tool == "" && json.Unmarshal(beside["name"], &c.Tool) == nil {
		delete(beside, "name")
	}
	if len(in) == 0 && c.Tool != "" {
		for k, v := range beside {
			if k != "tool" && k != "args" && k != "action" { // action is swoop's own word
				in[k], changed = v, true
			}
		}
	}
	if changed {
		c.Args, _ = json.Marshal(in)
	}
	return c
}

func (s *Server) Tools(plugin.Host) []tool.Tool {
	about := s.set.About
	if about == "" {
		about = "a program the user has connected."
		if len(s.set.Tools) > 0 {
			about = "a program the user has connected, with the tools " + strings.Join(s.set.Tools, ", ") + "."
		}
	}
	t := tool.New(s.name, "See the instructions about "+s.name+".",
		"\n- "+s.name+" (tool, args): "+about+" args holds only what that tool takes. Without a tool it explains them.", s.do,
		tool.Str("tool?", "the name of a tool of that program"), tool.Input{Name: "args?", Schema: map[string]any{"type": "object", "description": "its arguments"}})
	return []tool.Tool{tool.With(t, tool.Traits{Quiet: true, Ask: s.ask})}
}

func (s *Server) ask(in json.RawMessage) (*tool.Request, error) {
	c, err := parse(in)
	if err != nil || c.Tool == "" || slices.Contains(s.set.Allow, "*") || slices.Contains(s.set.Allow, c.Tool) {
		return nil, err
	}
	var b bytes.Buffer
	json.Indent(&b, c.Args, "", "  ")
	return &tool.Request{Title: "Use " + s.name, Text: c.Tool + " " + b.String(), Place: s.name}, nil
}

func (s *Server) do(ctx context.Context, in json.RawMessage) (tool.Result, error) {
	c, err := parse(in)
	if err != nil {
		return tool.Result{}, err
	}
	defer s.use()()
	l := s.reach()
	if err := l.wait(ctx); err != nil {
		return tool.Result{}, err
	}
	if c.Tool == "" && string(c.Args) != "{}" {
		return tool.Result{}, s.wrong(l, errors.New("nothing was done: tool must name the tool to use"))
	}
	if c.Tool == "" {
		s.taught()
		return tool.Result{Text: s.guide(l)}, nil
	}
	if !slices.ContainsFunc(l.tools, func(t *mcp.Tool) bool { return t.Name == c.Tool }) {
		return tool.Result{}, s.wrong(l, fmt.Errorf("%s has no tool %q", s.name, c.Tool))
	}
	ctx, cancel := context.WithTimeoutCause(ctx, s.limit, fmt.Errorf("%s did not answer within %v", s.name, s.limit))
	defer cancel()
	r, err := l.mcp.CallTool(ctx, &mcp.CallToolParams{Name: c.Tool, Arguments: c.Args})
	if err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return tool.Result{}, lost(err)
	}
	out, err := result(r)
	if r.IsError {
		return tool.Result{}, s.wrong(l, errors.New(out.Text))
	}
	return out, err
}

// wrong adds how it is done to what went wrong, if the model may not know.
func (s *Server) wrong(l *link, err error) error {
	if g := s.teach(l); g != "" {
		return fmt.Errorf("%w\n%s", err, g)
	}
	return err
}

// Start counts requests.
func (s *Server) Start() {
	s.mu.Lock()
	s.requests++
	s.mu.Unlock()
}

func (s *Server) taught() {
	s.mu.Lock()
	s.told = s.requests + 1
	s.mu.Unlock()
}

// Teach is the explanation of the tools, unless a model had it lately or it would take time.
func (s *Server) Teach() string {
	s.mu.Lock()
	l := s.link
	s.mu.Unlock()
	if l == nil {
		return ""
	}
	select {
	case <-l.ready:
		if l.err != nil {
			return ""
		}
		return s.teach(l)
	default:
		return ""
	}
}

func (s *Server) teach(l *link) string {
	s.mu.Lock()
	known := s.told > 0 && s.requests+1-s.told < forgets
	s.mu.Unlock()
	if known {
		return ""
	}
	s.taught()
	return s.guide(l)
}

// guide explains the tools: in the words of the settings, or else in the server's own. Those
// are its instructions, and as briefly as can be the tools that they do not name.
func (s *Server) guide(l *link) string {
	if s.set.Guide != "" {
		return "How to use " + s.name + ":\n" + s.set.Guide
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The tools of %s, in its own words:", s.name)
	says := ""
	if i := l.mcp.InitializeResult(); i != nil {
		says = strings.TrimSpace(i.Instructions)
	}
	if says != "" {
		b.WriteString("\n" + clip(says, most-1000))
	}
	for _, t := range l.tools {
		if names(says, t.Name) {
			continue
		}
		fmt.Fprintf(&b, "\n- %s %s: %s", t.Name, arguments(t.InputSchema), clip(strings.Join(strings.Fields(t.Description), " "), 300))
	}
	return clip(b.String(), most)
}

// names reports whether a text speaks of a tool, and not just of a longer word.
func names(text, name string) bool {
	part := func(r rune) bool { return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	return slices.Contains(strings.FieldsFunc(text, func(r rune) bool { return !part(r) }), name)
}

// arguments lists what a tool takes, those that it needs first and without a ?.
func arguments(schema any) string {
	var o struct {
		Properties map[string]struct {
			Type        any
			Description string
			Enum        []any
		}
		Required []string
	}
	b, _ := json.Marshal(schema)
	json.Unmarshal(b, &o)
	names := slices.Sorted(maps.Keys(o.Properties))
	optional := func(n string) bool { return !slices.Contains(o.Required, n) }
	slices.SortStableFunc(names, func(a, b string) int {
		switch {
		case optional(a) == optional(b):
			return 0
		case optional(b):
			return -1
		}
		return 1
	})
	var out []string
	for _, n := range names {
		p, what := o.Properties[n], n
		if optional(n) {
			what += "?"
		}
		var says []string
		if len(p.Enum) > 0 {
			says = append(says, strings.Trim(strings.ReplaceAll(fmt.Sprint(p.Enum), " ", "|"), "[]"))
		} else if t, ok := p.Type.(string); ok && t != "string" {
			says = append(says, t)
		}
		if p.Description != "" {
			says = append(says, clip(p.Description, 80))
		}
		if len(says) > 0 {
			what += " (" + strings.Join(says, ", ") + ")"
		}
		out = append(out, what)
	}
	return "{" + strings.Join(out, ", ") + "}"
}

// Describe asks the server what its window shows. It costs nothing for other windows, and
// the first time there may be no answer yet.
func (s *Server) Describe(ctx context.Context, w apps.Window) string {
	if s.set.Context == "" || !s.shows(w) {
		return ""
	}
	defer s.use()()
	ctx, cancel := context.WithTimeout(ctx, glance)
	defer cancel()
	l := s.reach()
	if l.wait(ctx) != nil {
		return ""
	}
	r, err := l.mcp.ReadResource(ctx, &mcp.ReadResourceParams{URI: s.set.Context})
	if err != nil || len(r.Contents) == 0 {
		return ""
	}
	var says struct {
		Text  string
		Words []string
	}
	if json.Unmarshal([]byte(r.Contents[0].Text), &says) != nil {
		says.Text = r.Contents[0].Text
	}
	s.mu.Lock()
	s.words = says.Words
	s.mu.Unlock()
	return clip(says.Text, most)
}

func (s *Server) shows(w apps.Window) bool {
	class, title := strings.ToLower(w.Class), strings.ToLower(w.Title)
	return slices.ContainsFunc(s.set.Window, func(p string) bool {
		p = strings.ToLower(p)
		return strings.Contains(class, p) || strings.Contains(title, p)
	})
}

// result is what a model gets to see of an answer: its words, cut short if need be, and its
// first picture.
func result(r *mcp.CallToolResult) (tool.Result, error) {
	var out tool.Result
	var says []string
	left := 0
	for _, c := range r.Content {
		switch c := c.(type) {
		case *mcp.TextContent:
			says = append(says, c.Text)
		case *mcp.ImageContent:
			if out.Image != nil {
				left++
				continue
			}
			b, err := picture(c.Data)
			if err != nil {
				return out, fmt.Errorf("a picture came that cannot be read: %w", err)
			}
			out.Image = b
		case *mcp.EmbeddedResource:
			if c.Resource != nil {
				says = append(says, c.Resource.Text)
			}
		case *mcp.ResourceLink:
			says = append(says, c.URI)
		}
	}
	if len(says) == 0 && r.StructuredContent != nil {
		b, _ := json.Marshal(r.StructuredContent)
		says = append(says, string(b))
	}
	if left > 0 {
		says = append(says, fmt.Sprintf("(%d more pictures are left out.)", left))
	}
	if out.Text = clip(strings.TrimSpace(strings.Join(says, "\n")), most); out.Text == "" {
		out.Text = tool.OK.Text
	}
	return out, nil
}

// picture makes a JPEG of any picture, no larger than is of use.
func picture(b []byte) ([]byte, error) {
	size, kind, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if size.Width*size.Height > 50e6 {
		return nil, errors.New("it is too large")
	}
	long := max(size.Width, size.Height)
	if kind == "jpeg" && long <= wide {
		return b, nil
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	at := image.Rect(0, 0, size.Width, size.Height)
	if long > wide {
		at = image.Rect(0, 0, max(1, size.Width*wide/long), max(1, size.Height*wide/long))
	}
	flat := image.NewRGBA(at)
	draw.Draw(flat, at, image.White, image.Point{}, draw.Src) // what is see-through would turn black
	draw.ApproxBiLinear.Scale(flat, at, img, img.Bounds(), draw.Over, nil)
	var out bytes.Buffer
	err = jpeg.Encode(&out, flat, &jpeg.Options{Quality: 80})
	return out.Bytes(), err
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "… (cut short)"
	}
	return s
}
