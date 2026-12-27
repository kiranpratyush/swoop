package loop

import (
	"context"
	"sync"
)

type soundKey struct{}

type sound struct {
	mu   sync.Mutex
	wavs [][]byte
	had  map[any]int // how many of them each listener was given
}

// WithSound makes room for what the user says during a request, as WAV files, for models
// that can listen.
func WithSound(ctx context.Context, wav []byte) context.Context {
	ctx = context.WithValue(ctx, soundKey{}, &sound{had: map[any]int{}})
	AddSound(ctx, wav)
	return ctx
}

// AddSound adds what was said since. It goes along with the next message.
func AddSound(ctx context.Context, wav []byte) {
	if s, _ := ctx.Value(soundKey{}).(*sound); s != nil && len(wav) > 0 {
		s.mu.Lock()
		s.wavs = append(s.wavs, wav)
		s.mu.Unlock()
	}
}

// Sound gives each listener every recording once: later messages for the same request are
// about something else.
func Sound(ctx context.Context, listener any) [][]byte {
	s, _ := ctx.Value(soundKey{}).(*sound)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	from := s.had[listener]
	s.had[listener] = len(s.wavs)
	return s.wavs[from:len(s.wavs):len(s.wavs)]
}
