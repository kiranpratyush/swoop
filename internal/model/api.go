// Package model runs the models: those that act, in an Env, and those that only think. It
// knows nothing of the place they act in but its tools and what can be seen there.
//
// Latency comes from overlapping work that a plain computer-use loop does in series:
// each action runs as soon as its own block has streamed in, while the model is still
// writing the next one; the screen is watched so we continue the moment it settles;
// and every batch returns a fresh screenshot, so the model never spends a turn asking.
package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"swoop/internal/loop"
	"swoop/internal/tool"
)

type Config struct {
	Model    string
	MaxTurns int
	Context  int64  // tokens after which a conversation is started afresh; 0 for the default
	Effort   string // empty: the fastest the model allows
	Extra    string // appended to the system prompt
	Trace    io.Writer
	Log      io.Writer
	Busy     func(what string) // told what the model is at when that takes long; may be nil
	Asking   func() bool       // optional: whether the user is being asked for approval
}

func (c Config) busy(format string, a ...any) {
	if c.Busy != nil {
		c.Busy(fmt.Sprintf(format, a...))
	}
}

type Agent struct {
	cfg    Config
	client anthropic.Client
	env    tool.Env
	msgs   []anthropic.MessageParam
	size   int64    // tokens in them
	recent []string // the last requests and replies
}

func New(cfg Config, client anthropic.Client, env tool.Env) *Agent {
	return &Agent{cfg: cfg, client: client, env: env}
}

func (a *Agent) Close() {}

// Warm opens the TLS connection and checks credentials while the user is still typing.
func (a *Agent) Warm(ctx context.Context) error {
	_, err := a.client.Models.Get(ctx, a.cfg.Model, anthropic.ModelGetParams{})
	return err
}

// Turn is the timing of one model round trip, in milliseconds.
type Turn struct {
	N           int     `json:"turn"`
	TTFT        float64 `json:"ttft_ms"`         // request to first streamed content
	FirstAction float64 `json:"first_action_ms"` // request to first action finished
	Model       float64 `json:"model_ms"`        // request to end of stream
	Tail        float64 `json:"tail_ms"`         // end of stream to last action finished
	Settle      float64 `json:"settle_ms"`
	Encode      float64 `json:"encode_ms"`
	Actions     int     `json:"actions"`
	In          int64   `json:"input_tokens"`
	Cached      int64   `json:"cache_read_tokens"`
	Out         int64   `json:"output_tokens"`

	same bool // nothing changed on the screen
	run  *runner
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// Run works on one instruction until the model replies without acting. New input
// interrupts it at once and is sent with a fresh screenshot.
func (a *Agent) Run(parent context.Context, task string, steer <-chan string) (string, error) {
	for {
		ctx, cancel := context.WithCancel(parent)
		redirect := make(chan string, 1)
		go func() {
			select {
			case s, ok := <-steer:
				if ok {
					redirect <- s
					cancel()
				}
			case <-ctx.Done():
			}
		}()
		reply, err := a.once(ctx, task)
		cancel()
		select {
		case s := <-redirect:
			task = loop.Redirected(s)
		default:
			return reply, err
		}
	}
}

func (a *Agent) once(ctx context.Context, task string) (string, error) {
	defer a.env.Leave()
	a.env.Enter()
	obs, err := a.env.Observe(ctx, false, false)
	if err != nil {
		return "", err
	}
	before := ""
	limit := tooLong
	if a.cfg.Context > 0 {
		limit = int(a.cfg.Context)
	}
	if a.size > int64(limit) {
		a.msgs, a.size = nil, 0
		if !strings.HasPrefix(task, loop.Resumed) && len(a.recent) > 0 {
			before = "Finished requests and your replies, only for when the new one refers to them:\n" + strings.Join(a.recent, "\n")
		}
	}
	texts, jpeg := message(before, task, obs)
	var content []anthropic.ContentBlockParamUnion
	if jpeg != nil {
		content = append(content, anthropic.NewImageBlockBase64("image/jpeg", base64.StdEncoding.EncodeToString(jpeg)))
	}
	for _, t := range texts {
		content = append(content, anthropic.NewTextBlock(t))
	}
	a.msgs = append(a.msgs, anthropic.NewUserMessage(content...))

	vain := trouble{}
	for n := 1; n <= a.cfg.MaxTurns; n++ {
		a.forget()
		turn := Turn{N: n}
		msg, results, err := a.step(ctx, &turn)
		if err != nil {
			note(Step{Model: turn.Model / 1e3, Cut: ctx.Err() != nil, In: turn.In})
			a.repair(msg, results)
			return "", err
		}
		a.size = turn.In
		a.msgs = append(a.msgs, msg.ToParam())
		if len(results) == 0 {
			a.cfg.report(turn)
			reply := text(msg)
			a.remember(task, reply)
			return reply, nil
		}
		obs, err := a.env.Observe(ctx, true, len(results) == 1 && msg.Content[len(msg.Content)-1].Name == "screenshot")
		if err != nil {
			a.msgs = append(a.msgs, anthropic.NewUserMessage(blocks(results)...))
			return "", err
		}
		turn.Settle, turn.Encode, turn.same = ms(obs.Settle), ms(obs.Encode), !obs.Changed
		last := results[len(results)-1]
		last.Content = append(last.Content, textPart(result(0, 0, obs, nothing(obs))+vain.word(turn.run, obs.Changed)+reminder(n, task)))
		if obs.JPEG != nil {
			last.Content = append(last.Content, imagePart(obs.JPEG))
		}
		a.msgs = append(a.msgs, anthropic.NewUserMessage(blocks(results)...))
		a.cfg.report(turn)
		if reply, ok := turn.run.over(obs); ok {
			a.msgs = append(a.msgs, anthropic.NewAssistantMessage(anthropic.NewTextBlock(reply)))
			a.remember(task, reply)
			return reply, nil
		}
	}
	return "", fmt.Errorf("stopped after %d turns; say \"continue\" to keep going (%w)", a.cfg.MaxTurns, loop.ErrTurns)
}

// A conversation keeps at most this many pictures of the screen. Leaving old ones out changes
// what is cached, so it is done rarely, and then many go at once.
const (
	maxPictures  = 16
	keepPictures = 4
)

// forget takes old pictures out of the conversation. What was done stays.
func (a *Agent) forget() {
	var at []*anthropic.ToolResultBlockParamContentUnion
	for _, m := range a.msgs {
		if m.OfUser == nil {
			continue
		}
		for _, b := range m.OfUser.Content {
			if r := b.OfToolResult; r != nil {
				for k := range r.Content {
					if r.Content[k].OfImage != nil {
						at = append(at, &r.Content[k])
					}
				}
			}
		}
	}
	if len(at) <= maxPictures {
		return
	}
	for _, c := range at[:len(at)-keepPictures] {
		*c = textPart("(An earlier picture of the screen, no longer kept.)")
	}
}

func (a *Agent) remember(task, reply string) {
	a.recent = append(a.recent, "User: "+clip(task, 500)+"\nYou: "+clip(reply, 400))
	a.recent = a.recent[max(0, len(a.recent)-12):]
}

// native are the tools that Anthropic's own computer toolset stands for.
var native = []string{"left_click", "right_click", "middle_click", "double_click", "triple_click", "left_click_drag", "mouse_move",
	"left_mouse_down", "left_mouse_up", "scroll", "type", "key", "hold_key", "wait", "zoom", "screenshot", "cursor_position"}

func (a *Agent) tools() []anthropic.ToolUnionParam {
	var out []anthropic.ToolUnionParam
	own := toolsOf(a.env)
	if isClaude(a.cfg.Model) && tool.Find(own, "left_click") != nil {
		out = append(out, anthropic.ToolUnionParam{OfComputerToolset20260801: &anthropic.ComputerToolset20260801Param{}})
		own = slices.DeleteFunc(slices.Clone(own), func(t tool.Tool) bool { return slices.Contains(native, t.Name()) })
	}
	for _, t := range own {
		if t.About() == "" {
			continue
		}
		out = append(out, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{Name: t.Name(), Description: anthropic.String(t.About()),
			InputSchema: anthropic.ToolInputSchemaParam{Properties: t.Inputs(), Required: t.Required()}}})
	}
	return out
}

func (a *Agent) params() anthropic.MessageNewParams {
	p := anthropic.MessageNewParams{
		Model:     a.cfg.Model,
		MaxTokens: 4096,
		System:    []anthropic.TextBlockParam{{Text: a.cfg.prompt(a.env)}},
		Messages:  a.msgs,
		Tools:     a.tools(),
		// Automatic breakpoint on the last block: each turn only pays for its new screenshot.
		CacheControl: anthropic.NewCacheControlEphemeralParam(),
	}
	if a.cfg.Effort == "" && (strings.HasPrefix(a.cfg.Model, "claude-haiku-5-5") || !isClaude(a.cfg.Model)) {
		p.Thinking = anthropic.ThinkingConfigParamUnion{OfDisabled: &anthropic.ThinkingConfigDisabledParam{}}
	} else {
		effort := a.cfg.Effort
		if effort == "" {
			effort = "low"
		}
		p.OutputConfig = anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(effort)}
		p.MaxTokens = 16000
	}
	return p
}

// step streams one response and runs its actions as they arrive. On error it returns
// whatever had completed, so the conversation can record what really happened.
func (a *Agent) step(ctx context.Context, t *Turn) (*anthropic.Message, []*anthropic.ToolResultBlockParam, error) {
	start := time.Now()
	stream := a.client.Messages.NewStreaming(ctx, a.params())
	defer stream.Close()

	queue := make(chan anthropic.ToolUseBlock, 64)
	type outcome struct {
		results []*anthropic.ToolResultBlockParam
		err     error
	}
	finished := make(chan outcome, 1)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		rs, err := a.execute(runCtx, queue, start, t)
		finished <- outcome{rs, err}
	}()

	msg := &anthropic.Message{}
	var streamErr error
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			streamErr = err
			break
		}
		switch e := ev.AsAny().(type) {
		case anthropic.ContentBlockStartEvent:
			if t.TTFT == 0 {
				t.TTFT = ms(time.Since(start))
			}
		case anthropic.ContentBlockStopEvent:
			if use, ok := msg.Content[e.Index].AsAny().(anthropic.ToolUseBlock); ok {
				queue <- use
			}
		}
	}
	close(queue)
	if streamErr == nil {
		streamErr = stream.Err()
	}
	if streamErr != nil {
		stop()
	}
	end := time.Now()
	t.Model = ms(end.Sub(start))
	out := <-finished
	if len(out.results) > 0 {
		t.Tail = ms(time.Since(end))
	}
	t.Actions = len(out.results)
	bill(a.cfg.Model, msg.Usage, time.Now())
	t.In = msg.Usage.InputTokens + msg.Usage.CacheCreationInputTokens + msg.Usage.CacheReadInputTokens
	t.Cached, t.Out = msg.Usage.CacheReadInputTokens, msg.Usage.OutputTokens

	switch {
	case streamErr != nil:
		return msg, out.results, streamErr
	case out.err != nil:
		return msg, out.results, out.err
	case msg.StopReason == anthropic.StopReasonRefusal:
		return msg, out.results, errors.New("the model declined to continue with this task")
	case msg.StopReason == anthropic.StopReasonMaxTokens:
		return msg, out.results, errors.New("the model's reply was cut off at the token limit")
	}
	return msg, out.results, nil
}

// execute runs actions as they arrive. A failed action halts the rest of its batch, as
// the toolset contract requires; a returned error halts the whole run.
func (a *Agent) execute(ctx context.Context, queue <-chan anthropic.ToolUseBlock, start time.Time, t *Turn) ([]*anthropic.ToolResultBlockParam, error) {
	run := &runner{env: a.env, log: a.cfg.Log, start: start}
	var results []*anthropic.ToolResultBlockParam
	for use := range queue {
		r := &anthropic.ToolResultBlockParam{ToolUseID: use.ID}
		if use.ToolsetName != "" {
			r.ToolsetName = anthropic.String(use.ToolsetName)
		}
		results = append(results, r)
		res, err := run.run(ctx, use.Name, use.Input)
		if err != nil {
			r.IsError = anthropic.Bool(true)
			res.Text = err.Error()
		}
		r.Content = []anthropic.ToolResultBlockParamContentUnion{textPart(res.Text)}
		if res.Image != nil {
			r.Content = append(r.Content, imagePart(res.Image))
		}
	}
	t.FirstAction, t.run = run.first, run
	return results, run.halt
}

// repair records an interrupted turn. The history must stay valid (every tool_use
// answered) and truthful (actions that ran are remembered), or the next instruction fails.
func (a *Agent) repair(msg *anthropic.Message, results []*anthropic.ToolResultBlockParam) {
	const note = "The previous turn was interrupted. Look at the screen before continuing."
	var kept []anthropic.ContentBlockParamUnion
	if msg != nil {
		done := map[string]bool{}
		for _, r := range results {
			done[r.ToolUseID] = true
		}
		for _, b := range msg.Content {
			if use, ok := b.AsAny().(anthropic.ToolUseBlock); ok && done[use.ID] && json.Valid(use.Input) {
				kept = append(kept, b.ToParam())
			}
		}
	}
	if len(kept) == 0 || len(kept) != len(results) {
		a.msgs = append(a.msgs, anthropic.NewUserMessage(anthropic.NewTextBlock(note)))
		return
	}
	a.msgs = append(a.msgs, anthropic.NewAssistantMessage(kept...),
		anthropic.NewUserMessage(append(blocks(results), anthropic.NewTextBlock(note))...))
}

func nothing(o *tool.Seen) []string {
	if o.Changed {
		return nil
	}
	return []string{"Nothing visibly changed."}
}

func (c Config) report(t Turn) {
	s := Step{Model: t.Model / 1e3, Acting: (t.Tail + t.Settle + t.Encode) / 1e3, In: t.In}
	if r := t.run; r != nil {
		s.Did, s.Waiting, s.Asked, s.Failed, s.Same = r.did, r.waited.Seconds(), r.asked.Seconds(), r.broke, t.same && r.acts > 0
	}
	note(s)
	fmt.Fprintf(c.Log, "  turn %d: first token %.0fms, first action %.0fms, model %.0fms, +actions %.0fms, settle %.0fms, encode %.0fms | %d in (%d cached), %d out\n",
		t.N, t.TTFT, t.FirstAction, t.Model, t.Tail, t.Settle, t.Encode, t.In, t.Cached, t.Out)
	if c.Trace != nil {
		json.NewEncoder(c.Trace).Encode(t)
	}
}

func blocks(rs []*anthropic.ToolResultBlockParam) []anthropic.ContentBlockParamUnion {
	out := make([]anthropic.ContentBlockParamUnion, len(rs))
	for i, r := range rs {
		out[i] = anthropic.ContentBlockParamUnion{OfToolResult: r}
	}
	return out
}

func textPart(s string) anthropic.ToolResultBlockParamContentUnion {
	return anthropic.ToolResultBlockParamContentUnion{OfText: &anthropic.TextBlockParam{Text: s}}
}

func imagePart(jpeg []byte) anthropic.ToolResultBlockParamContentUnion {
	b := anthropic.NewImageBlockBase64("image/jpeg", base64.StdEncoding.EncodeToString(jpeg))
	return anthropic.ToolResultBlockParamContentUnion{OfImage: b.OfImage}
}

func text(m *anthropic.Message) string {
	var s []string
	for _, b := range m.Content {
		if t, ok := b.AsAny().(anthropic.TextBlock); ok {
			s = append(s, t.Text)
		}
	}
	return strings.Join(s, "\n")
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
