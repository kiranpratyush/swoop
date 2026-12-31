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

// notebooks stands in for Brain Ink, and writes down how it is used.
type notebooks struct {
	mu   sync.Mutex
	used []string
}

func (n *notebooks) offer(t *testing.T) *servers.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "notebooks"}, nil)
	needs := map[string]string{"navigate": "action", "ask": "kind", "write_on_page": "commands", "look_at_page": "", "look_at_notebook": "", "find_picture": "query"}
	for name, need := range needs {
		s.AddTool(&mcp.Tool{Name: name, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(_ context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a map[string]any
			json.Unmarshal(r.Params.Arguments, &a)
			says := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Done."}}}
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
	os.WriteFile(path, fmt.Appendf(nil, `{"mcpServers":{"brainink":{"command":"","url":%q}}}`, web.URL), 0o600)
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
