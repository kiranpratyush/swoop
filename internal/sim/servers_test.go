package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"swoop/internal/servers"
)

// What Brain Ink's own docs/swoop has as its line, and the gist of what it says of its tools.
const (
	notebookAbout = "Brain Ink, the user's notebooks on this computer, with handwriting, texts, tables and diagrams. Never use the mouse or keyboard to write, change, select, move or delete anything there. Its tools: edit_page {changes: [{do: add, replace, move, resize, delete; id, text, old, place}]} for texts, tables, code and Mermaid diagrams, navigate {action: page, next_page, prev_page, open, new, undo, redo; value}, ask {kind: ask, check, explain, draw, imagine; text}, write_on_page {commands: \"ELLIPSE cx cy rx ry\\nLINE x1,y1 x2,y2\\nNOTE | text\"} only for handwriting, underlining, circling and sketching, look_at_page {} for the open page."
	notebookGuide = "navigate {action: next_page, prev_page, page, open, new, undo or redo; value: the page number or the notebook's title}. ask {kind: ask, explain, check, draw or answer; text}: its own agent answers on the page. write_on_page {commands}: one per line, such as NOTE | text, or ELLIPSE cx cy rx ry. look_at_page and look_at_notebook show what is there, find_picture {query} finds reference pictures. Leave notebook and page out for what is open."
)

// notebooks stands in for Brain Ink, and writes down how it is used.
type notebooks struct {
	mu   sync.Mutex
	used []string
}

func (n *notebooks) offer(t *testing.T) *servers.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "notebooks"}, &mcp.ServerOptions{Instructions: notebookGuide})
	needs := map[string]string{"navigate": "action", "ask": "kind", "write_on_page": "commands", "edit_page": "changes", "look_at_page": "", "look_at_notebook": "", "find_picture": "query"}
	for name, need := range needs {
		s.AddTool(&mcp.Tool{Name: name, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(_ context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a map[string]any
			json.Unmarshal(r.Params.Arguments, &a)
			says := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Done."}}}
			if name == "look_at_page" {
				says = &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Page 1 of the notebook Orders is open. It holds what was put there, and has room below."}}}
			}
			if _, ok := a[need]; need != "" && !ok {
				says = &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: need + " is missing"}}}
			}
			if name == "navigate" && !slices.Contains([]any{"page", "next_page", "prev_page", "open", "new", "undo", "redo"}, a["action"]) {
				says = &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "no such action"}}}
			}
			n.mu.Lock()
			defer n.mu.Unlock()
			n.used = append(n.used, fmt.Sprintf("%s %s", name, r.Params.Arguments))
			return says, nil
		})
	}
	web := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	path := filepath.Join(t.TempDir(), "mcp.json")
	b, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"brainink": servers.Settings{URL: web.URL, About: notebookAbout, Allow: []string{"*"}}}})
	os.WriteFile(path, b, 0o600)
	all, err := servers.Load(path)
	if err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
	t.Cleanup(func() { all[0].Close(); web.Close() })
	return all[0]
}

// The model knows a server by one line until it needs more.
func TestLiveServer(t *testing.T) {
	for _, x := range []struct{ name, says, want string }{
		{"navigate", "Go to page 7 in my notebook", `navigate "action":"page" 7`},
		{"open", "Open my algebra notebook in Brain Ink", `navigate "action":"open" lgebra`},
		{"write", "Write buy milk on the page of my notebook that is open, by hand", `write_on_page milk`},
		{"ask", "Let Brain Ink's agent check what I wrote on this page", `ask "kind":"check"`},
	} {
		live(t, x.name, func(t *testing.T, run func(place, ...string) []string) error {
			o, n := New(), &notebooks{}
			o.tools = append(o.tools, n.offer(t).Tools(nil)...)
			replies := run(o, x.says)
			all := strings.ReplaceAll(strings.Join(n.used, "\n"), `": `, `":`)
			t.Logf("%s\n%q", all, replies)
			for _, w := range strings.Fields(x.want) {
				if !strings.Contains(all, w) {
					return fmt.Errorf("no %s in %q", w, n.used)
				}
			}
			return nil
		})
	}
}
