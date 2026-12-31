package servers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	starting = 20 * time.Second // for a server to start, or to be reached
	rest     = 2 * time.Second  // before one that failed is tried again
	idle     = 10 * time.Minute // after which one that nobody uses is let go of
)

// link is a connection, from the attempt to make one until it is lost.
type link struct {
	ready chan struct{} // closed when the attempt is over
	mcp   *mcp.ClientSession
	tools []*mcp.Tool
	err   error
	began time.Time
	said  tail
}

// reach returns the connection there is, or begins to make one. It does not wait.
func (s *Server) reach() *link {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.link; l != nil {
		select {
		case <-l.ready:
			if l.err == nil || time.Since(l.began) < rest {
				return l
			}
		default:
			return l
		}
	}
	l := &link{ready: make(chan struct{}), began: time.Now()}
	s.link = l
	go s.connect(l)
	return l
}

func (s *Server) connect(l *link) {
	defer close(l.ready)
	ctx, cancel := context.WithTimeout(context.Background(), starting)
	defer cancel()
	c := mcp.NewClient(&mcp.Implementation{Name: "swoop", Version: "1"}, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}})
	l.mcp, l.err = c.Connect(ctx, s.transport(&l.said), nil)
	if l.err == nil {
		for t, err := range l.mcp.Tools(ctx, nil) {
			if err != nil {
				l.err = err
				l.mcp.Close()
				break
			}
			if len(s.set.Tools) == 0 || slices.Contains(s.set.Tools, t.Name) {
				l.tools = append(l.tools, t)
			}
		}
	}
	if l.err != nil {
		l.err = fmt.Errorf("%s cannot be reached: %w%s", s.name, l.err, l.said.last())
		return
	}
	go func() {
		l.mcp.Wait()
		s.drop(l)
	}()
}

// drop forgets a connection, so that the next use makes a new one.
func (s *Server) drop(l *link) {
	s.mu.Lock()
	if s.link == l {
		s.link = nil
	}
	s.mu.Unlock()
}

// wait is for the attempt to end, or ctx.
func (l *link) wait(ctx context.Context) error {
	select {
	case <-l.ready:
		return l.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// use keeps the connection from being let go of until done is called, and for a while after.
func (s *Server) use() (done func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy++
	if s.quiet != nil {
		s.quiet.Stop()
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.busy--; s.busy == 0 {
			s.quiet = time.AfterFunc(s.idle, func() {
				s.mu.Lock()
				free := s.busy == 0
				s.mu.Unlock()
				if free {
					s.Close()
				}
			})
		}
	}
}

// Close lets go of the server. One that is used again after that is connected to again.
func (s *Server) Close() error {
	s.mu.Lock()
	l := s.link
	s.link = nil
	s.mu.Unlock()
	if l == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), starting)
	defer cancel()
	if l.wait(ctx) != nil {
		return nil
	}
	return l.mcp.Close()
}

func (s *Server) transport(said *tail) mcp.Transport {
	if s.set.URL != "" {
		return &mcp.StreamableClientTransport{Endpoint: s.set.URL, DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: headers(s.set.Headers)}}
	}
	c := exec.Command(s.set.Command, s.set.Args...)
	c.Stderr = said
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); s.set.own || !secret(name) {
			c.Env = append(c.Env, e)
		}
	}
	for k, v := range s.set.Env {
		c.Env = append(c.Env, k+"="+os.ExpandEnv(v))
	}
	return &mcp.CommandTransport{Command: c, TerminateDuration: time.Second}
}

// secret is for what a server gets only if its settings say so.
func secret(name string) bool {
	name = strings.ToUpper(name)
	return strings.HasSuffix(name, "_KEY") || strings.HasSuffix(name, "_TOKEN") || strings.HasSuffix(name, "_SECRET") || strings.HasSuffix(name, "_PASSWORD")
}

type headers map[string]string

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h {
		r.Header.Set(k, os.ExpandEnv(v))
	}
	return http.DefaultTransport.RoundTrip(r)
}

// tail keeps the end of what a program complains about.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	t.b = t.b[max(0, len(t.b)-300):]
	return len(p), nil
}

func (t *tail) last() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s := strings.TrimSpace(string(t.b)); s != "" {
		return " (it says: " + s[strings.LastIndexByte(s, '\n')+1:] + ")"
	}
	return ""
}

// lost puts the end of a connection in words that keep a model from simply trying again.
func lost(err error) error {
	if errors.Is(err, mcp.ErrConnectionClosed) {
		return errors.New("it ended before it answered, so this may or may not have been done. Look before you try again")
	}
	return err
}
