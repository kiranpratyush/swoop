package model

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"swoop/internal/dirs"
	"swoop/internal/loop"
	"swoop/internal/tool"
)

// CLI works in an Env through a CLI that the user is signed in to: Claude Code, GitHub
// Copilot or Google's agy. One process stays alive for the whole session, with its own
// tools switched off or refused: the only thing it can do is call "act" on a token-protected MCP server inside this process.
type CLI struct {
	cfg   Config
	env   tool.Env
	dir   string
	token string
	srv   *http.Server
	url   string

	mu      sync.Mutex // guards the fields below
	proc    process
	ctx     context.Context // current run
	stop    context.CancelCauseFunc
	batches map[string]*batch
	last    *batch
	acting  string    // the action that is running, if the wait is not for the model
	asked   time.Time // when the model last got something to respond to
	turn    int
	task    string // what it is working on
	ttft    float64
	usage   cliUsage
	recent  []string // the last requests and replies
	carry   string   // what a fresh process has to be told of them
	spare   process  // a fresh one that is to take over; nil if none is needed
	vain    trouble

	final   chan string // gets the reply that came with the last actions
	closed  bool
	winding chan struct{} // closed once the CLI is through with a run that ended early; nil if none did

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
- Your only tool is act. Give it the whole list of actions you can already predict; they run in order, as you write them. An empty list takes a screenshot.`

const pixelHint = `
- Coordinates are pixels in the most recent full screenshot, never in a zoomed image.`

func NewCLI(cfg Config, env tool.Env) (*CLI, error) {
	dir, err := os.MkdirTemp(dirs.Private(), "swoop-")
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	c := &CLI{cfg: cfg, env: env, dir: dir, token: rand.Text(), url: "http://" + l.Addr().String() + "/mcp"}
	c.srv = &http.Server{Handler: http.HandlerFunc(c.serve), ReadHeaderTimeout: 5 * time.Second}
	go c.srv.Serve(l)
	return c, nil
}

func (c *CLI) Close() {
	c.kill()
	c.mu.Lock()
	spare := c.spare
	c.spare, c.closed = nil, true
	c.mu.Unlock()
	if spare != nil {
		spare.kill()
	}
	c.srv.Close()
	os.RemoveAll(c.dir)
}

func (c *CLI) kill() {
	c.mu.Lock()
	p := c.proc
	c.proc = nil
	c.mu.Unlock()
	if p != nil {
		p.kill()
	}
}

// Warm starts the CLI, so its startup happens before the first instruction.
func (c *CLI) Warm(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proc != nil {
		return nil
	}
	if c.proc, c.spare = c.spare, nil; c.proc != nil {
		return nil
	}
	p, err := c.start()
	if err != nil {
		return err
	}
	c.proc = p
	return nil
}

func (c *CLI) start() (process, error) {
	schema, _ := json.Marshal(actTool(toolsOf(c.env)))
	hint := cliHint + pixelHint
	if isGemini(c.cfg.Model) {
		hint = cliHint + gridHint
	}
	return startCLI(c.dir, c.cfg.Model, c.cfg.Effort, c.cfg.prompt(c.env)+hint, &actor{c.url, c.token, schema})
}

func (c *CLI) Run(ctx context.Context, task string, steer <-chan string) (string, error) {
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
func (c *CLI) once(parent context.Context, task string, steer <-chan string) (reply, redirect string, err error) {
	if err := c.Warm(parent); err != nil {
		return "", "", err
	}
	if err := c.unwind(parent); err != nil {
		return "", "", err
	}
	c.renew()
	defer c.env.Leave()
	c.env.Enter()
	obs, err := c.observe(parent, false, false)
	if err != nil {
		return "", "", err
	}
	ctx, stop := context.WithCancelCause(parent)
	defer stop(nil)
	c.mu.Lock()
	texts, jpeg := message(c.carry, task, obs)
	c.carry, c.task = "", task
	c.mu.Unlock()
	c.mu.Lock()
	proc := c.proc
	if proc == nil {
		c.mu.Unlock()
		return "", "", errors.New("the model's CLI is not running")
	}
	c.ctx, c.stop, c.batches, c.last = ctx, stop, map[string]*batch{}, nil
	c.asked, c.turn, c.ttft, c.vain = time.Now(), 0, 0, trouble{}
	final := make(chan string, 1)
	c.final = final
	c.mu.Unlock()
	if err := proc.say(jpeg, loop.Sound(parent, c), texts...); err != nil {
		c.kill()
		return "", "", fmt.Errorf("the model's CLI stopped listening: %w", err)
	}

	scans := map[int]*scanner{}
	open := map[int]*batch{}
	counts := map[int]int{}
	var long writing
	interrupted := false
	done := ctx.Done()
	var giveUp <-chan time.Time
	const patience = 8 * time.Second
	slow := time.NewTimer(patience)
	defer slow.Stop()
	for {
		select {
		case reply := <-final:
			if interrupted {
				continue
			}
			c.finishAll()
			c.wind(proc)
			c.remember(task, reply)
			return reply, "", nil
		case <-slow.C:
			c.mu.Lock()
			waited, acting := time.Since(c.asked), c.acting
			c.mu.Unlock()
			if c.cfg.Asking != nil && c.cfg.Asking() {
				// the user knows what it waits for
			} else if acting != "" {
				fmt.Fprintf(c.cfg.Log, "  still waiting for %s to finish (%.0fs); say or type something to interrupt\n", acting, waited.Seconds())
			} else if waited >= patience {
				fmt.Fprintf(c.cfg.Log, "  still waiting for the model (%.0fs); say or type something to interrupt\n", waited.Seconds())
				c.cfg.busy("still thinking (%.0f s)", waited.Seconds())
			}
			slow.Reset(patience)
		case e, ok := <-proc.stream():
			if !ok || e.err != nil {
				c.kill()
				if e.err == nil {
					e.err = errors.New("the model's CLI exited")
				}
				return "", "", e.err
			}
			if e.Type == "result" {
				c.finishAll()
				c.mu.Lock()
				note(Step{Model: time.Since(c.asked).Seconds(), Cut: interrupted, In: c.usage.In + c.usage.Create + c.usage.Read})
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
					return "", "", fmt.Errorf("the model failed: %s", clip(e.Result+e.Subtype, 300))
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
				long = writing{since: time.Now()}
				if v.ContentBlock.Name == toolName {
					scans[v.Index], open[v.Index], counts[v.Index] = &scanner{}, c.batch(v.ContentBlock.ID), 0
				}
			case "content_block_delta":
				if s := scans[v.Index]; s != nil && v.Delta.Type == "input_json_delta" {
					for _, a := range s.feed(v.Delta.PartialJSON) {
						open[v.Index].offer(counts[v.Index], a)
						counts[v.Index]++
						long = writing{since: time.Now()}
					}
					if n := len(s.cur); long.due(time.Now()) && n > 0 {
						c.cfg.busy("writing, %d characters so far", n)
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
			c.env.Leave()
			proc.interrupt()
			giveUp = time.After(3 * time.Second)
		case <-giveUp:
			c.mu.Lock()
			note(Step{Model: time.Since(c.asked).Seconds(), Cut: true})
			c.mu.Unlock()
			c.kill()
			if redirect != "" {
				return "", redirect, nil
			}
			return "", "", context.Cause(ctx)
		}
	}
}

// wind lets the CLI end a run whose reply the user has already. It has nothing left to do
// but say so, and that must be read before it is given anything else.
func (c *CLI) wind(p process) {
	through := make(chan struct{})
	c.mu.Lock()
	c.winding = through
	c.mu.Unlock()
	go func() {
		defer close(through)
		for e := range p.stream() {
			if e.err != nil {
				c.discard(p)
				return
			}
			if e.Type == "result" {
				return
			}
			if u := e.Event.Usage; e.Event.Type == "message_delta" {
				c.mu.Lock()
				if c.proc == p {
					c.usage = u
				}
				c.mu.Unlock()
			}
		}
	}()
}

// unwind waits for that, but not for long: the user has asked for something new.
func (c *CLI) unwind(ctx context.Context) error {
	c.mu.Lock()
	through, p := c.winding, c.proc
	c.winding = nil
	c.mu.Unlock()
	if through == nil {
		return nil
	}
	select {
	case <-through:
	default:
		if p != nil {
			p.interrupt()
		}
		select {
		case <-through:
		case <-time.After(3 * time.Second):
			c.discard(p)
		case <-ctx.Done():
			c.discard(p) // it may still answer, and nobody would be reading
			return context.Cause(ctx)
		}
	}
	return c.Warm(ctx) // if it is gone
}

// discard ends a process, unless another has taken its place.
func (c *CLI) discard(p process) {
	c.mu.Lock()
	mine := p != nil && c.proc == p
	if mine {
		c.proc, c.usage = nil, cliUsage{}
		c.carry = c.earlier()
	}
	c.mu.Unlock()
	if mine {
		p.kill()
	}
}

func (c *CLI) earlier() string {
	return "Finished requests and your replies, only for when the new one refers to them:\n" + strings.Join(c.recent, "\n")
}

// tooLong is when a conversation is worth restarting: every turn sends all of it again,
// old screenshots included, which costs time and money and ends in a slow compaction.
const tooLong = 60_000

// tooSeen is the same for Gemini. Old pictures slow it down far more: 30 of them take it
// from 3 seconds a turn to 5.
const tooSeen = 25_000

// remember notes how a request went. If the conversation has become overlong, a fresh one
// gets ready beside it, and takes over with the next request that finds it ready.
func (c *CLI) remember(task, reply string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recent = append(c.recent, "User: "+clip(task, 500)+"\nYou: "+clip(reply, 400))
	c.recent = c.recent[max(0, len(c.recent)-12):]
	if c.usage.In+c.usage.Create+c.usage.Read < c.limit() || c.proc == nil {
		return
	}
	if c.spare != nil || c.closed {
		return
	}
	if p, err := c.start(); err == nil {
		c.spare = p
	}
}

// renew lets the fresh conversation take over. It is told only what was asked and answered.
func (c *CLI) renew() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.spare == nil || !c.spare.warm() {
		return
	}
	go c.proc.kill()
	c.proc, c.spare, c.usage = c.spare, nil, cliUsage{}
	c.carry = c.earlier()
}

func (c *CLI) limit() int64 {
	if c.cfg.Context > 0 {
		return c.cfg.Context
	}
	if isGemini(c.cfg.Model) {
		return tooSeen
	}
	return tooLong
}

func (c *CLI) finishAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range c.batches {
		b.finish()
	}
}

// batch finds or creates the batch for a tool call; the output stream and the MCP
// request race to get here first.
func (c *CLI) batch(id string) *batch {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.batches[id]
	if b == nil {
		b = newBatch(c.ctx, &runner{env: c.env, log: c.cfg.Log, start: c.asked, grid: isGemini(c.cfg.Model)}, c.last)
		c.batches[id], c.last = b, b
	}
	return b
}

func (c *CLI) observe(ctx context.Context, acted, look bool) (*tool.Seen, error) {
	c.see.Lock()
	defer c.see.Unlock()
	return c.env.Observe(ctx, acted, look)
}

// serve is the smallest MCP server that Claude Code accepts: JSON-RPC over POST.
func (c *CLI) serve(w http.ResponseWriter, r *http.Request) {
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
		reply["result"] = map[string]any{"tools": []any{actTool(toolsOf(c.env))}}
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

// sameBreath is less than any model needs to answer: a call that comes so soon was written
// together with the one before it. A look asked for in that way would show the same again.
const sameBreath = 150 * time.Millisecond

func (c *CLI) act(req context.Context, id string, actions []json.RawMessage) ([]any, error) {
	c.mu.Lock()
	ctx, stop, final := c.ctx, c.stop, c.final
	if ctx == nil || ctx.Err() != nil {
		c.mu.Unlock()
		return nil, errors.New("no task is running")
	}
	if len(actions) == 0 && c.turn > 0 && time.Since(c.asked) < sameBreath {
		c.mu.Unlock()
		c.batch(id).finish() // the next one waits for it
		return []any{map[string]any{"type": "text", "text": "The result of the actions before this shows it already."}}, nil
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
	c.acting = "the actions"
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
	var pics []picture
	var reports []string
	done := 0
	for i, r := range b.results {
		if err := b.errs[i]; err != nil {
			reports = append(reports, fmt.Sprintf("Action %d failed: %v. Later actions were not run.", i+1, err))
			break
		}
		done++
		if r.Text != "OK" {
			reports = append(reports, fmt.Sprintf("Action %d: %s", i+1, r.Text))
		}
		if r.Image != nil {
			pics = append(pics, picture{fmt.Sprintf("Action %d, zoomed image:", i+1), r.Image})
		}
	}
	obs, err := c.observe(ctx, len(actions) > 0, len(actions) == 0)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	again := c.vain.word(b.r, obs.Changed) + reminder(t.N, c.task)
	c.mu.Unlock()
	if obs.JPEG != nil {
		pics = append(pics, picture{"\nCurrent screen:", obs.JPEG})
	}
	t.Settle, t.Encode, t.same, t.run = ms(obs.Settle), ms(obs.Encode), !obs.Changed, b.r
	c.mu.Lock()
	u := c.usage
	c.asked, c.ttft = time.Now(), 0
	c.mu.Unlock()
	t.In, t.Cached, t.Out = u.In+u.Create+u.Read, u.Read, u.Out
	c.cfg.report(t)
	if reply, ok := b.r.over(obs); ok && len(actions) == done {
		select {
		case final <- reply:
			return []any{map[string]any{"type": "text", "text": "All carried out, and the user has your reply. Nothing is left to do: say only OK."}}, nil
		default:
		}
	}
	told := result(done, len(actions), obs, reports) + again
	c.mu.Lock()
	proc := c.proc
	c.mu.Unlock()
	if len(pics) > 0 && proc != nil && proc.show(pics) {
		say(told + "\n\nWhat there is to see comes in the next message.")
		return content, nil
	}
	say(told)
	for _, x := range pics {
		say(x.about)
		content = append(content, map[string]any{"type": "image", "mimeType": "image/jpeg", "data": base64.StdEncoding.EncodeToString(x.jpeg)})
	}
	return content, nil
}

// actTool folds all tools into one that takes a list of actions, so that a whole batch
// costs one turn. Arguments with the same name share a description.
func actTool(tools []tool.Tool) map[string]any {
	var names []string
	props := map[string]any{}
	type use struct {
		of    []string
		about string
	}
	uses := map[string][]use{}
	for _, t := range tools {
		if t.About() == "" { // not worth a mention
			continue
		}
		names = append(names, t.Name())
		for k, v := range t.Inputs() {
			schema, _ := v.(map[string]any)
			about, _ := schema["description"].(string)
			if props[k] == nil {
				c := maps.Clone(schema)
				props[k] = c
			}
			i := slices.IndexFunc(uses[k], func(u use) bool { return u.about == about })
			if i < 0 {
				uses[k] = append(uses[k], use{about: about})
				i = len(uses[k]) - 1
			}
			uses[k][i].of = append(uses[k][i].of, t.Name())
		}
	}
	for k, us := range uses {
		about := make([]string, 0, len(us))
		for _, u := range us {
			switch {
			case u.about == "":
			case len(us) == 1:
				about = append(about, u.about)
			case len(u.of) > 3:
				about = append([]string{u.about}, about...)
			default:
				about = append(about, strings.Join(u.of, ", ")+": "+u.about)
			}
		}
		if p := props[k].(map[string]any); len(about) > 0 {
			p["description"] = strings.Join(about, "; ")
		}
	}
	props["action"] = map[string]any{"type": "string", "enum": names}
	return map[string]any{
		"name":        "act",
		"description": "Perform actions in order, then return what there is to see once things have settled. Stops at the first action that fails.",
		"inputSchema": map[string]any{
			"type": "object", "required": []string{"actions"},
			"properties": map[string]any{"actions": map[string]any{"type": "array", "items": map[string]any{
				"type": "object", "required": []string{"action"},
				"properties": props,
			}}},
		},
	}
}
