package agent

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"swoop/internal/apps"
	"swoop/internal/loop"
)

// ClaudeCLI drives the desktop through the user's signed-in Claude Code CLI. One
// process stays alive for the whole session, with its own tools switched off: the only
// thing it can do is call "act" on a token-protected MCP server inside this process.
type ClaudeCLI struct {
	cfg   Config
	desk  *Desktop
	dir   string
	token string
	srv   *http.Server
	url   string

	mu      sync.Mutex // guards the fields below
	proc    *cliProc
	ctx     context.Context // current run
	stop    context.CancelCauseFunc
	batches map[string]*batch
	last    *batch
	acting  string    // the action that is running, if the wait is not for the model
	asked   time.Time // when the model last got something to respond to
	turn    int
	ttft    float64
	usage   cliUsage
	recent  []string // the last requests and replies
	carry   string   // what a fresh process has to be told of them

	see sync.Mutex // one capture at a time
}

type cliUsage struct {
	In     int64 `json:"input_tokens"`
	Create int64 `json:"cache_creation_input_tokens"`
	Read   int64 `json:"cache_read_input_tokens"`
	Out    int64 `json:"output_tokens"`
}

type cliEvent struct {
	Type    string
	Subtype string
	Result  string
	IsError bool    `json:"is_error"`
	Cost    float64 `json:"total_cost_usd"` // of the whole process so far
	Event   struct {
		Type         string
		Index        int
		ContentBlock struct{ Type, ID, Name string } `json:"content_block"`
		Delta        struct {
			Type        string
			PartialJSON string `json:"partial_json"`
		}
		Usage cliUsage
	}
	err error
}

const toolName = "mcp__swoop__act"

const cliHint = `
- Your only tool is act. Give it the whole list of actions you can already predict; they run in order, as you write them. An empty list takes a screenshot.
- Coordinates are pixels in the most recent full screenshot, never in a zoomed image.`

func NewClaudeCLI(cfg Config, desk *Desktop) (*ClaudeCLI, error) {
	if _, err := exec.LookPath("claude"); err != nil {
		return nil, errors.New("the claude CLI is not installed")
	}
	dir, err := os.MkdirTemp(os.Getenv("XDG_RUNTIME_DIR"), "swoop-")
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	c := &ClaudeCLI{cfg: cfg, desk: desk, dir: dir, token: rand.Text(), url: "http://" + l.Addr().String() + "/mcp"}
	c.srv = &http.Server{Handler: http.HandlerFunc(c.serve), ReadHeaderTimeout: 5 * time.Second}
	go c.srv.Serve(l)
	return c, nil
}

func (c *ClaudeCLI) Close() {
	c.kill()
	c.srv.Close()
	os.RemoveAll(c.dir)
}

func (c *ClaudeCLI) kill() {
	c.mu.Lock()
	p := c.proc
	c.proc = nil
	c.mu.Unlock()
	if p != nil {
		p.kill()
	}
}

// Warm starts the CLI, so its startup happens before the first instruction.
func (c *ClaudeCLI) Warm(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proc != nil {
		return nil
	}
	// The token goes in a private file: command lines are visible to every process.
	conf, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"swoop": map[string]any{
		"type": "http", "url": c.url, "headers": map[string]string{"Authorization": "Bearer " + c.token},
	}}})
	path := c.dir + "/mcp.json"
	if err := os.WriteFile(path, conf, 0o600); err != nil {
		return err
	}
	p, err := startCLI(c.dir, c.cfg.Model, c.cfg.Effort, system+cliHint+c.cfg.Extra,
		"--mcp-config", path, "--allowedTools", toolName)
	c.proc = p
	return err
}

func (c *ClaudeCLI) Run(ctx context.Context, task string, steer <-chan string) (string, error) {
	for {
		reply, redirect, err := c.once(ctx, task, steer)
		if err != nil || redirect == "" {
			return reply, err
		}
		task = loop.Redirected(redirect)
	}
}

// once sends one message and follows it to its result. If new input arrives first, it
// interrupts the model and returns that input: waiting for a natural pause would feel deaf.
func (c *ClaudeCLI) once(parent context.Context, task string, steer <-chan string) (reply, redirect string, err error) {
	if err := c.Warm(parent); err != nil {
		return "", "", err
	}
	defer c.desk.Release()
	c.desk.Follow()
	obs, err := c.observe(parent, false, false)
	if err != nil {
		return "", "", err
	}
	ctx, stop := context.WithCancelCause(parent)
	defer stop(nil)
	texts := []string{task}
	c.mu.Lock()
	if c.carry != "" {
		texts, c.carry = []string{c.carry, task}, ""
	}
	c.mu.Unlock()
	if obs.Note != "" {
		texts = append(texts, obs.Note)
	}
	c.mu.Lock()
	proc := c.proc
	if proc == nil {
		c.mu.Unlock()
		return "", "", errors.New("the claude CLI is not running")
	}
	c.ctx, c.stop, c.batches, c.last = ctx, stop, map[string]*batch{}, nil
	c.asked, c.turn, c.ttft = time.Now(), 0, 0
	c.mu.Unlock()
	if err := proc.say(obs.JPEG, texts...); err != nil {
		c.kill()
		return "", "", fmt.Errorf("the claude CLI stopped listening: %w", err)
	}

	scans := map[int]*scanner{}
	open := map[int]*batch{}
	counts := map[int]int{}
	interrupted := false
	done := ctx.Done()
	var giveUp <-chan time.Time
	const patience = 8 * time.Second
	slow := time.NewTimer(patience)
	defer slow.Stop()
	for {
		select {
		case <-slow.C:
			c.mu.Lock()
			waited, acting := time.Since(c.asked), c.acting
			c.mu.Unlock()
			if acting != "" {
				fmt.Fprintf(c.cfg.Log, "  still waiting for %s to finish (%.0fs); say or type something to interrupt\n", acting, waited.Seconds())
			} else if waited >= patience {
				fmt.Fprintf(c.cfg.Log, "  still waiting for Claude (%.0fs); say or type something to interrupt\n", waited.Seconds())
			}
			slow.Reset(patience)
		case e, ok := <-proc.events:
			if !ok || e.err != nil {
				c.kill()
				if e.err == nil {
					e.err = errors.New("the claude CLI exited")
				}
				return "", "", e.err
			}
			if e.Type == "result" {
				c.finishAll()
				c.mu.Lock()
				waitedFor(time.Since(c.asked), 0)
				c.mu.Unlock()
				switch {
				case redirect != "":
					return "", redirect, nil
				case interrupted:
					if errors.Is(context.Cause(ctx), loop.ErrTurns) {
						c.remember(task, "(not finished)")
					}
					return "", "", context.Cause(ctx)
				case e.IsError:
					return "", "", fmt.Errorf("claude: %s", clip(e.Result+e.Subtype, 300))
				}
				c.remember(task, e.Result)
				return e.Result, "", nil
			}
			slow.Reset(patience)
			if interrupted {
				continue
			}
			v := e.Event
			switch v.Type {
			case "content_block_start":
				c.mu.Lock()
				if c.ttft == 0 {
					c.ttft = ms(time.Since(c.asked))
				}
				c.mu.Unlock()
				if v.ContentBlock.Name == toolName {
					scans[v.Index], open[v.Index], counts[v.Index] = &scanner{}, c.batch(v.ContentBlock.ID), 0
				}
			case "content_block_delta":
				if s := scans[v.Index]; s != nil && v.Delta.Type == "input_json_delta" {
					for _, a := range s.feed(v.Delta.PartialJSON) {
						open[v.Index].offer(counts[v.Index], a)
						counts[v.Index]++
					}
				}
			case "content_block_stop":
				delete(scans, v.Index)
			case "message_delta":
				c.mu.Lock()
				c.usage = v.Usage
				c.mu.Unlock()
			}
		case s, ok := <-steer:
			if !ok {
				steer = nil
				continue
			}
			redirect = strings.TrimSpace(redirect + " " + s)
			stop(errors.New("redirected"))
		case <-done:
			done, interrupted = nil, true
			c.finishAll()
			c.desk.Release()
			proc.interrupt()
			giveUp = time.After(3 * time.Second)
		case <-giveUp:
			c.kill()
			if redirect != "" {
				return "", redirect, nil
			}
			return "", "", context.Cause(ctx)
		}
	}
}

// tooLong is when a conversation is worth restarting: every turn sends all of it again,
// old screenshots included, which costs time and money and ends in a slow compaction.
const tooLong = 60_000

// remember notes how a request went and, between requests, replaces an overlong
// conversation by a fresh one that is told only what was asked and answered.
func (c *ClaudeCLI) remember(task, reply string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recent = append(c.recent, "User: "+clip(task, 500)+"\nYou: "+clip(reply, 400))
	c.recent = c.recent[max(0, len(c.recent)-12):]
	if c.usage.In+c.usage.Create+c.usage.Read < c.limit() || c.proc == nil {
		return
	}
	old := c.proc
	c.proc, c.usage = nil, cliUsage{}
	c.carry = "(Earlier in this conversation, for reference:\n" + strings.Join(c.recent, "\n") + ")"
	go old.kill()
	go c.Warm(context.Background())
}

func (c *ClaudeCLI) limit() int64 {
	if c.cfg.Context > 0 {
		return c.cfg.Context
	}
	return tooLong
}

func (c *ClaudeCLI) finishAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range c.batches {
		b.finish()
	}
}

// batch finds or creates the batch for a tool call; the output stream and the MCP
// request race to get here first.
func (c *ClaudeCLI) batch(id string) *batch {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.batches[id]
	if b == nil {
		b = newBatch(c.ctx, &runner{desk: c.desk, log: c.cfg.Log, start: c.asked}, c.last)
		c.batches[id], c.last = b, b
	}
	return b
}

func (c *ClaudeCLI) observe(ctx context.Context, acted, look bool) (*Observation, error) {
	c.see.Lock()
	defer c.see.Unlock()
	return c.desk.Observe(ctx, acted, look)
}

// serve is the smallest MCP server that Claude Code accepts: JSON-RPC over POST.
func (c *ClaudeCLI) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+c.token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var q struct {
		ID     json.RawMessage
		Method string
		Params struct {
			ProtocolVersion string
			Name            string
			Arguments       struct{ Actions []json.RawMessage }
			Meta            map[string]any `json:"_meta"`
		}
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if q.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": q.ID}
	switch q.Method {
	case "initialize":
		reply["result"] = map[string]any{"protocolVersion": q.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": "swoop", "version": "1"}}
	case "ping":
		reply["result"] = map[string]any{}
	case "tools/list":
		reply["result"] = map[string]any{"tools": []any{actTool(c.desk.apps)}}
	case "tools/call":
		id, _ := q.Params.Meta["claudecode/toolUseId"].(string)
		if id == "" {
			id = "rpc-" + string(q.ID)
		}
		content, err := c.act(r.Context(), id, q.Params.Arguments.Actions)
		if err != nil {
			content = []any{map[string]any{"type": "text", "text": err.Error()}}
		}
		reply["result"] = map[string]any{"content": content, "isError": err != nil}
	default:
		reply["error"] = map[string]any{"code": -32601, "message": "method not found"}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(reply)
}

func (c *ClaudeCLI) act(req context.Context, id string, actions []json.RawMessage) ([]any, error) {
	c.mu.Lock()
	ctx, stop := c.ctx, c.stop
	if ctx == nil || ctx.Err() != nil {
		c.mu.Unlock()
		return nil, errors.New("no task is running")
	}
	c.turn++
	t := Turn{N: c.turn, TTFT: c.ttft, Model: ms(time.Since(c.asked)), Actions: len(actions)}
	c.mu.Unlock()
	if t.N > c.cfg.MaxTurns {
		err := fmt.Errorf("stopped after %d turns; say \"continue\" to keep going (%w)", c.cfg.MaxTurns, loop.ErrTurns)
		stop(err)
		return nil, err
	}
	b := c.batch(id)
	for i, a := range actions {
		b.offer(i, a)
	}
	b.finish()
	called := time.Now()
	c.mu.Lock()
	c.acting = "the desktop"
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.acting = ""
		c.mu.Unlock()
	}()
	select {
	case <-b.done:
	case <-req.Done():
		return nil, req.Err()
	}
	t.Tail, t.FirstAction = ms(time.Since(called)), b.r.first
	if b.r.halt != nil {
		stop(b.r.halt)
		return nil, b.r.halt
	}
	var content []any
	say := func(s string) { content = append(content, map[string]any{"type": "text", "text": s}) }
	show := func(jpeg []byte) {
		content = append(content, map[string]any{"type": "image", "mimeType": "image/jpeg", "data": base64.StdEncoding.EncodeToString(jpeg)})
	}
	for i, r := range b.results {
		if err := b.errs[i]; err != nil {
			say(fmt.Sprintf("Action %d failed: %v. Later actions were not run.", i+1, err))
			break
		}
		if r.Text != "OK" {
			say(fmt.Sprintf("Action %d: %s", i+1, r.Text))
		}
		if r.Image != nil {
			say(fmt.Sprintf("Action %d, zoomed image:", i+1))
			show(r.Image)
		}
	}
	obs, err := c.observe(ctx, len(actions) > 0, len(actions) == 0)
	if err != nil {
		return nil, err
	}
	if len(actions) > 0 && !obs.Changed {
		say("Nothing visibly changed.")
	}
	if obs.Note != "" {
		say(obs.Note)
	}
	if obs.JPEG != nil {
		say("Current screen:")
		show(obs.JPEG)
	}
	t.Settle, t.Encode = ms(obs.Settle), ms(obs.Encode)
	c.mu.Lock()
	u := c.usage
	c.asked, c.ttft = time.Now(), 0
	c.mu.Unlock()
	t.In, t.Cached, t.Out = u.In+u.Create+u.Read, u.Read, u.Out
	c.cfg.report(t)
	return content, nil
}

func actTool(with []apps.App) map[string]any {
	point := func(d string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": d}
	}
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	num := func(d string) map[string]any { return map[string]any{"type": "number", "description": d} }
	names := []string{"left_click", "right_click", "middle_click", "double_click", "triple_click",
		"left_click_drag", "mouse_move", "left_mouse_down", "left_mouse_up", "scroll", "type", "key", "hold_key", "wait", "zoom",
		"focus_window", "launch_app", "open_url", "window", "workspace", "monitor", "media", "omarchy", "ask_planner"}
	props := map[string]any{
		"coordinate":       point("[x, y] for clicks, mouse_move, scroll, and the end of a drag"),
		"start_coordinate": point("[x, y] where a drag starts"),
		"region":           point("[x0, y0, x1, y1] to zoom into"),
		"text":             str("Text to type; your question for ask_planner; key or combination such as Return or ctrl+s; or modifiers held during a click"),
		"scroll_direction": map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}},
		"scroll_amount":    map[string]any{"type": "integer", "description": "Wheel notches"},
		"duration":         num("Seconds, for wait and hold_key"),
		"repeat":           map[string]any{"type": "integer", "description": "Times to press a key"},
		"id":               str("focus_window, window: id from the window list"),
		"name":             str("launch_app: name from the list of installed apps"),
		"url":              str("open_url: full https address, opened in the default browser"),
		"op":               str("window, media: what to do"),
		"to":               str("window, workspace, monitor: the target"),
		"command":          str("omarchy: the command and its arguments"),
	}
	for _, a := range with {
		names = append(names, a.Name())
		for k, v := range a.Inputs() {
			if props[k] == nil {
				props[k] = v
			}
		}
	}
	props["action"] = map[string]any{"type": "string", "enum": names}
	return map[string]any{
		"name":        "act",
		"description": "Perform desktop actions in order, then return a screenshot taken once the screen settles. Stops at the first action that fails.",
		"inputSchema": map[string]any{
			"type": "object", "required": []string{"actions"},
			"properties": map[string]any{"actions": map[string]any{"type": "array", "items": map[string]any{
				"type": "object", "required": []string{"action"},
				"properties": props,
			}}},
		},
	}
}
