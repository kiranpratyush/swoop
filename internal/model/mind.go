package model

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"swoop/internal/dirs"
	"swoop/internal/loop"
)

// cliMind thinks through any of the CLIs, none of which gets a tool.
type cliMind struct {
	model, effort, prompt, dir string
	turn                       chan struct{} // held while a question is being answered

	cost atomic.Int64 // spent by the current process, in millionths of a dollar

	mu     sync.Mutex
	proc   process
	spare  process  // a fresh one that is to take over; nil if none is needed
	size   int64    // tokens in the conversation
	recent []string // the last questions, in short, and answers
	carry  bool     // the process does not know of them yet
	closed bool
}

func NewCLIMind(model, effort, prompt string) (loop.Mind, error) {
	dir, err := os.MkdirTemp(dirs.Private(), "swoop-")
	if err != nil {
		return nil, err
	}
	return &cliMind{model: model, effort: effort, prompt: prompt, dir: dir, turn: make(chan struct{}, 1)}, nil
}

func (m *cliMind) Warm(context.Context) error {
	_, err := m.running()
	return err
}

func (m *cliMind) running() (process, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proc == nil {
		m.proc, m.spare = m.spare, nil
	}
	if m.proc == nil {
		p, err := startCLI(m.dir, m.model, m.effort, m.prompt, nil)
		if err != nil {
			return nil, err
		}
		m.proc = p
	}
	return m.proc, nil
}

// drop discards a process that can no longer be trusted; the next question starts another.
func (m *cliMind) drop(p process) {
	m.mu.Lock()
	mine := m.proc == p
	if mine {
		m.proc, m.size, m.carry = nil, 0, true
	}
	m.mu.Unlock()
	if mine {
		p.kill()
	}
}

func (m *cliMind) Close() {
	m.mu.Lock()
	p, spare := m.proc, m.spare
	m.spare, m.closed = nil, true
	m.mu.Unlock()
	if p != nil {
		m.drop(p)
	}
	if spare != nil {
		spare.kill()
	}
	os.RemoveAll(m.dir)
}

func (m *cliMind) Ask(ctx context.Context, question string, jpeg []byte) (string, error) {
	select {
	case m.turn <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	m.renew()
	p, err := m.running()
	asked := clip(gist(question), 300)
	m.mu.Lock()
	if m.carry && len(m.recent) > 0 {
		question = "(Earlier, for reference:\n" + strings.Join(m.recent, "\n") + ")\n\n" + question
	}
	m.carry = false
	m.mu.Unlock()
	if err == nil {
		err = p.say(jpeg, loop.Sound(ctx, m), question)
	}
	if err != nil {
		if p != nil {
			m.drop(p)
		}
		<-m.turn
		return "", err
	}
	type answer struct {
		text string
		err  error
	}
	got := make(chan answer, 1)
	finished := make(chan struct{})
	go func() { // reads to the end even if nobody is waiting, so answers never shift by one
		defer func() { <-m.turn }()
		defer close(finished)
		for e := range p.stream() {
			if u := e.Event.Usage; u.In+u.Create+u.Read > 0 {
				m.mu.Lock()
				m.size = u.In + u.Create + u.Read
				m.mu.Unlock()
			}
			switch {
			case e.err != nil:
				m.drop(p)
				got <- answer{err: e.err}
				return
			case e.Type == "result" && e.IsError:
				got <- answer{err: fmt.Errorf("the planner failed: %s", clip(e.Result+e.Subtype, 200))}
				return
			case e.Type == "result" && strings.TrimSpace(e.Result) == "":
				got <- answer{err: errors.New("the planner gave no answer")}
				return
			case e.Type == "result":
				m.cost.Store(int64(e.Cost * 1e6))
				m.mu.Lock()
				m.recent = append(m.recent, asked+" -> "+clip(e.Result, 300))
				m.recent = m.recent[max(0, len(m.recent)-8):]
				m.mu.Unlock()
				got <- answer{text: strings.TrimSpace(e.Result)}
				return
			}
		}
		got <- answer{err: errors.New("the CLI exited")}
	}()
	select {
	case a := <-got:
		return a.text, a.err
	case <-ctx.Done():
		p.interrupt()
		go func() {
			select {
			case <-finished:
			case <-time.After(3 * time.Second):
				m.drop(p)
			}
		}()
		return "", ctx.Err()
	}
}

// gist is the line of a question that says what it is about. What the planner missed, and
// for the senior model what the user asked, stand before it.
func gist(question string) string {
	first, _, _ := strings.Cut(question, "\n")
	about := ""
	for l := range strings.Lines(question) {
		l = strings.TrimSpace(l)
		if s, ok := strings.CutPrefix(l, "The user asked: "); ok && about == "" {
			about = clip(s, 150) + ": "
		}
		for _, k := range []string{"NEW:", "STUCK:", "ASKED:", "REVIEW:"} {
			if strings.HasPrefix(l, k) {
				return about + l
			}
		}
	}
	return first
}

// Rest gets a fresh process ready beside a conversation that has grown long, between
// requests. Until it is, the old one goes on answering, so that nobody waits for a start.
func (m *cliMind) Rest() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.size <= m.limit() || m.proc == nil || m.spare != nil || m.closed {
		return
	}
	if p, err := startCLI(m.dir, m.model, m.effort, m.prompt, nil); err == nil {
		m.spare = p
	}
}

// renew lets it take over. Only whoever holds the turn may call it.
func (m *cliMind) renew() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.spare == nil || !m.spare.warm() {
		return
	}
	if m.proc != nil {
		go m.proc.kill()
	}
	m.proc, m.spare, m.size, m.carry = m.spare, nil, 0, true
}

func (m *cliMind) limit() int64 {
	if isGemini(m.model) {
		return tooSeen
	}
	return tooLong
}

type apiMind struct {
	model, effort, prompt string
	client                anthropic.Client
	mu                    sync.Mutex
	msgs                  []anthropic.MessageParam
	size                  int64
	recent                []string
	carry                 bool
}

func NewAPIMind(model, effort, prompt string, client anthropic.Client) loop.Mind {
	if effort == "" {
		effort = "low"
	}
	return &apiMind{model: model, effort: effort, prompt: prompt, client: client}
}

func (m *apiMind) Close()                     {}
func (m *apiMind) Warm(context.Context) error { return nil } // shares the executor's connection

// Rest replaces a conversation that has grown long, between requests.
func (m *apiMind) Rest() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.size > tooLong {
		m.msgs, m.size, m.carry = nil, 0, true
	}
}

func (m *apiMind) Ask(ctx context.Context, question string, jpeg []byte) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	asked := clip(gist(question), 300)
	if m.carry && len(m.recent) > 0 {
		question = "(Earlier, for reference:\n" + strings.Join(m.recent, "\n") + ")\n\n" + question
	}
	m.carry = false
	blocks := []anthropic.ContentBlockParamUnion{anthropic.NewTextBlock(question)}
	if jpeg != nil {
		blocks = append(blocks, anthropic.NewImageBlockBase64("image/jpeg", base64.StdEncoding.EncodeToString(jpeg)))
	}
	ask := anthropic.NewUserMessage(blocks...)
	p := anthropic.MessageNewParams{
		Model: m.model, MaxTokens: 4000,
		System:       []anthropic.TextBlockParam{{Text: m.prompt}},
		Messages:     append(m.msgs[:len(m.msgs):len(m.msgs)], ask),
		CacheControl: anthropic.NewCacheControlEphemeralParam(),
	}
	if !isClaude(m.model) || strings.Contains(m.model, "haiku") {
		p.Thinking = anthropic.ThinkingConfigParamUnion{OfDisabled: &anthropic.ThinkingConfigDisabledParam{}}
	} else {
		p.OutputConfig = anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(m.effort)}
	}
	stream := m.client.Messages.NewStreaming(ctx, p)
	defer stream.Close()
	msg := &anthropic.Message{}
	for stream.Next() {
		if err := msg.Accumulate(stream.Current()); err != nil {
			return "", err
		}
	}
	if err := stream.Err(); err != nil {
		return "", err
	}
	bill(m.model, msg.Usage, time.Now())
	if msg.StopReason == anthropic.StopReasonRefusal || text(msg) == "" {
		return "", errors.New("the planner gave no answer")
	}
	reply := strings.TrimSpace(text(msg))
	m.msgs = append(p.Messages, msg.ToParam())
	m.size = msg.Usage.InputTokens + msg.Usage.CacheCreationInputTokens + msg.Usage.CacheReadInputTokens
	m.recent = append(m.recent, asked+" -> "+clip(reply, 300))
	m.recent = m.recent[max(0, len(m.recent)-8):]
	return reply, nil
}
