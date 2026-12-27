// Package voice is swoop's ears and mouth: streaming speech recognition and speech
// synthesis, both on-device. Audio never leaves the machine; only the transcript does.
package voice

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"swoop/internal/dirs"
	"sync/atomic"
	"time"
	"unicode"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

const (
	rate      = 16000
	frame     = rate / 50 // 20ms
	DefaultID = "sherpa-onnx-nemotron-speech-streaming-en-0.6b-560ms-int8-2026-04-25"
	StopID    = "sherpa-onnx-kws-zipformer-gigaspeech-3.3M-2024-01-01"
	VoiceID   = "vits-piper-en_US-ljspeech-medium"

	// ClearID, if it is installed, speaks in tests: the recognisers hear it best. It was
	// trained on recordings for research, so swoop does not come with it.
	ClearID = "vits-piper-en_US-lessac-medium"
)

// ModelDir is where models live.
func ModelDir() string {
	return filepath.Join(dirs.Data(), "swoop", "models")
}

type Kind int

const (
	Partial Kind = iota
	Final
	Stop // said "stop": reported at once, before the sentence ends
)

type Event struct {
	Kind Kind
	Text string
	Alt  string // what the other model heard, if a Final and it differs
	// Lag is how long after the speaker fell silent this was produced.
	Lag   time.Duration
	Audio []float32 // what was said, if a Final and the listener has Keep set
}

// Recognizer pairs two models. The large one writes sentences but works in 560ms
// chunks and mishears a lone clipped "stop" as "top"; the tiny one only knows the stop
// words and catches them within a fraction of a second.
type Recognizer struct {
	r    *sherpa.OnlineRecognizer
	stop *sherpa.KeywordSpotter
}

// stopKeywords are spelled in the spotter's own word pieces: "stop" twice, "cancel".
const stopKeywords = "▁ST O P\n▁S T O P\n▁CAN CE L"

func LoadRecognizer(id string) (*Recognizer, error) {
	dir := filepath.Join(ModelDir(), id)
	if _, err := os.Stat(filepath.Join(dir, "tokens.txt")); err != nil {
		return nil, fmt.Errorf("speech model not found in %s: run swoop setup voice", dir)
	}
	c := sherpa.OnlineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: rate, FeatureDim: 80},
		ModelConfig: sherpa.OnlineModelConfig{
			Transducer: sherpa.OnlineTransducerModelConfig{
				Encoder: filepath.Join(dir, "encoder.int8.onnx"),
				Decoder: filepath.Join(dir, "decoder.int8.onnx"),
				Joiner:  filepath.Join(dir, "joiner.int8.onnx"),
			},
			Tokens: filepath.Join(dir, "tokens.txt"), NumThreads: 2, Provider: "cpu",
		},
		DecodingMethod: "greedy_search",
		// Its own endpointing stays off: it fires while the next word is still inside the
		// model's lookahead, which cuts that word off. Listen decides instead.
	}
	r := sherpa.NewOnlineRecognizer(&c)
	if r == nil {
		return nil, errors.New("could not load the speech model")
	}
	dir = filepath.Join(ModelDir(), StopID)
	if _, err := os.Stat(filepath.Join(dir, "tokens.txt")); err != nil {
		return nil, fmt.Errorf("stop-word model not found in %s: run swoop setup voice", dir)
	}
	k := spotter(2, 0.15)
	if k == nil {
		return nil, errors.New("could not load the stop-word model")
	}
	return &Recognizer{r, k}, nil
}

func spotter(score, threshold float32) *sherpa.KeywordSpotter {
	dir := filepath.Join(ModelDir(), StopID)
	const v = "-epoch-12-avg-2-chunk-16-left-64"
	return sherpa.NewKeywordSpotter(&sherpa.KeywordSpotterConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: rate, FeatureDim: 80},
		ModelConfig: sherpa.OnlineModelConfig{
			Transducer: sherpa.OnlineTransducerModelConfig{
				Encoder: filepath.Join(dir, "encoder"+v+".int8.onnx"),
				Decoder: filepath.Join(dir, "decoder"+v+".onnx"),
				Joiner:  filepath.Join(dir, "joiner"+v+".int8.onnx"),
			},
			Tokens: filepath.Join(dir, "tokens.txt"), NumThreads: 1, Provider: "cpu",
		},
		MaxActivePaths: 4, KeywordsScore: score, KeywordsThreshold: threshold,
		KeywordsBuf: stopKeywords, KeywordsBufSize: len(stopKeywords),
	})
}

// Second hears a finished sentence again, as a whole. Any recogniser will do.
type Second interface {
	// Hear transcribes one utterance. If stale reports true before it begins, nobody waits
	// for the answer any more.
	Hear(samples []float32, stale func() bool) string
	// Expect tells it which names are around. It must not block.
	Expect(names []string)
}

// Listener turns an audio stream into events.
type Listener struct {
	Rec *Recognizer
	// EndSilence is how long a pause ends an utterance.
	EndSilence time.Duration
	// Patience is the same for a sentence that Ready does not know: people stop to think in
	// the middle of those for longer than between two commands.
	Patience time.Duration
	Ready    func(string) bool // may be nil
	Second   Second            // may be nil
	// Echo reports whether swoop itself is speaking. Whatever is heard then is
	// probably our own voice, so only "stop" gets through.
	Echo func() bool
	// Whole reports that a sentence needs nothing more, so there is no point in waiting
	// out the pause. May be nil.
	Whole func(string) bool
	Muted atomic.Bool
	Keep  bool // add the sound to final events
	// Hurry is for when a model hears the sound itself: the transcript need not be the best.
	Hurry bool
}

// Listen reads 16 kHz mono s16le audio until EOF.
func (l *Listener) Listen(audio io.Reader, out func(Event)) error {
	s := sherpa.NewOnlineStream(l.Rec.r)
	ks := sherpa.NewKeywordStream(l.Rec.stop)
	defer func() { sherpa.DeleteOnlineStream(s); sherpa.DeleteOnlineStream(ks) }()
	raw := make([]byte, frame*2)
	buf := make([]float32, frame)
	var (
		asked    atomic.Int64
		room     noiseFloor
		quiet    time.Duration
		text     string
		speaking bool // someone spoke in this utterance
		echo     bool // this utterance overlapped our own voice
		stopped  bool // "stop" was already reported for this utterance
		length   time.Duration
		newest   time.Duration // value of length when the text last changed
		all      []float32     // the utterance so far, for the second model
		second   chan string   // its answer, asked for as soon as speech pauses
		better   string
		whole    bool      // better is a whole command
		ready    bool      // better is a command, though it might go on
		flushed  bool      // the stop-word spotter has already been given this pause
		pushed   bool      // and so has the streaming model
		preroll  []float32 // the moment before speech, so its first sound is not cut off
	)
	const step = 20 * time.Millisecond
	decode := func() {
		for l.Rec.r.IsReady(s) {
			l.Rec.r.Decode(s)
		}
		text = strings.TrimSpace(l.Rec.r.GetResult(s).Text)
	}
	spot := func(samples []float32) {
		ks.AcceptWaveform(rate, samples)
		for l.Rec.stop.IsReady(ks) {
			l.Rec.stop.Decode(ks)
			if l.Rec.stop.GetResult(ks).Keyword != "" {
				l.Rec.stop.Reset(ks)
				if !stopped {
					stopped = true
					out(Event{Kind: Stop, Text: "stop", Lag: quiet})
				}
			}
		}
	}
	reset := func() {
		sherpa.DeleteOnlineStream(s)
		sherpa.DeleteOnlineStream(ks)
		s, ks = sherpa.NewOnlineStream(l.Rec.r), sherpa.NewKeywordStream(l.Rec.stop)
		text, speaking, echo, stopped, quiet, length, newest = "", false, false, false, 0, 0, 0
		all, second, better, whole, ready, flushed, pushed = nil, nil, "", false, false, false, false
	}
	for {
		if _, err := io.ReadFull(audio, raw); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		if l.Muted.Load() {
			if speaking || text != "" {
				reset()
			}
			continue
		}
		var sum float64
		for i := range buf {
			v := float32(int16(binary.LittleEndian.Uint16(raw[i*2:]))) / 32768
			buf[i] = v
			sum += float64(v) * float64(v)
		}
		level := math.Sqrt(sum / frame)
		loud := level > max(room.update(level)*2.5, 0.004)
		if loud {
			if quiet >= 300*time.Millisecond {
				newest = length // they went on after a pause, and the words for it take a moment
			}
			quiet, speaking = 0, true
			second, better, whole, ready, flushed, pushed = nil, "", false, false, false, false // there is more to hear
		} else {
			quiet += step
		}
		// Nothing is recognised until there is sound. Besides saving CPU, this means a
		// stream never times out and resets in the middle of the first word.
		if !speaking {
			preroll = append(preroll, buf...)
			preroll = preroll[max(0, len(preroll)-rate*3/10):]
			continue
		}
		if l.Echo != nil && l.Echo() {
			echo = true
		}
		heard := buf
		if len(preroll) > 0 {
			heard, preroll = append(preroll, buf...), nil
		}
		length += step
		if l.Second != nil && !echo {
			all = append(all, heard...)
		}
		spot(heard)
		before := text
		s.AcceptWaveform(rate, heard)
		decode()
		if text != before {
			newest = length
			if !echo {
				out(Event{Kind: Partial, Text: text})
			}
		}

		// The second model works through the pause that ends a sentence, so it adds no wait.
		if l.Second != nil && second == nil && better == "" && quiet >= 160*time.Millisecond && quiet-step < 160*time.Millisecond && len(all) > 0 && !echo {
			second = make(chan string, 1)
			turn := asked.Add(1)
			go func(out chan<- string, samples []float32) {
				// Someone who hesitates asks several times over; only the last one counts.
				out <- l.Second.Hear(samples, func() bool { return asked.Load() != turn })
			}(second, slices.Clone(all))
		}
		if second != nil {
			select {
			case better = <-second:
				second = nil
				whole = l.Whole != nil && l.Whole(better)
				ready = l.Ready != nil && l.Ready(better)
			default:
			}
		}
		// The streaming models lag by their lookahead. Silence pushes the last words out.
		// The spotter gets it early. The recogniser mishears the rest of a sentence that goes
		// on after it, so it waits until that is unlikely, yet not so long that it adds a wait.
		if !flushed && quiet >= 200*time.Millisecond {
			flushed = true
			spot(make([]float32, rate*6/10))
		}
		push := 500 * time.Millisecond
		if l.Second == nil || ready || l.Hurry {
			push = 200 * time.Millisecond
		}
		if !pushed && quiet >= push && !(whole && meaningful(text)) {
			pushed = true
			s.AcceptWaveform(rate, make([]float32, rate*6/10))
			decode()
		}
		enough := l.EndSilence
		if !ready {
			enough = max(enough, l.Patience)
		}
		ended := quiet >= enough || whole && quiet >= 240*time.Millisecond
		if ended && second != nil {
			wait := 600 * time.Millisecond
			if l.Hurry {
				wait = 50 * time.Millisecond
			}
			select {
			case better = <-second:
			case <-time.After(wait): // a busy machine: go with what there is
			}
			second = nil
		}
		if ended && !whole && quiet < enough+1200*time.Millisecond && unfinished(better) {
			continue
		}
		// The backstop for noisy rooms, where the level never drops.
		stalled := (text != "" && length-newest > 2500*time.Millisecond) || length > 30*time.Second
		if !ended && !stalled {
			continue
		}
		t0 := time.Now()
		if ended {
			if !whole || !meaningful(text) { // else the command is known, and this only costs time
				if !pushed {
					s.AcceptWaveform(rate, make([]float32, rate*6/10))
				}
				s.InputFinished()
				decode()
			}
		}
		if stalled && !ended && l.Second != nil && !echo {
			better = l.Second.Hear(all, func() bool { return false })
		}
		if !stopped && (isStop(text) || isStop(better)) {
			stopped = true
			out(Event{Kind: Stop, Text: text, Lag: quiet + time.Since(t0)})
		}
		best, alt := text, ""
		if meaningful(better) {
			best, alt = choose(text, better, whole || ready)
		}
		if !meaningful(text) {
			best = "" // the second model makes words of anything: noise, and songs above all
		}
		if !echo && meaningful(best) && !(stopped && (isOnlyStop(text) || isOnlyStop(best))) {
			e := Event{Kind: Final, Text: best, Alt: alt, Lag: quiet + time.Since(t0)}
			if l.Keep {
				e.Audio = all
			}
			out(e)
		}
		reset()
	}
}

// noiseFloor tracks the room's background level as the quietest 100ms of the last two
// seconds. Speech always has gaps, so this follows a hissy microphone or a fan within
// moments, yet does not creep up while someone is talking.
type noiseFloor struct {
	sum    float64
	n      int
	recent []float64
}

func (f *noiseFloor) update(level float64) float64 {
	f.sum += level
	if f.n++; f.n == 5 {
		f.recent = append(f.recent, f.sum/5)
		f.recent = f.recent[max(0, len(f.recent)-20):]
		f.sum, f.n = 0, 0
	}
	if len(f.recent) == 0 {
		return level
	}
	return slices.Min(f.recent)
}

// choose picks which of the two versions of a sentence leads. On real recordings the
// streaming model makes fewer mistakes, but it can lose the last word. Commands and code are
// for the second model, which knows the names on show.
func choose(text, better string, command bool) (best, alt string) {
	a, b := words(text), words(better)
	switch {
	case slices.Equal(a, b):
		return better, "" // it has the punctuation
	case command || len(b) > len(a) && slices.Equal(a, b[:len(a)]):
		return better, text
	}
	return text, better
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' })
}

var (
	stopWords = map[string]bool{"stop": true, "cancel": true, "abort": true, "halt": true}
	leadIns   = map[string]bool{"no": true, "wait": true, "okay": true, "ok": true, "hey": true, "please": true, "oh": true}
	fillers   = map[string]bool{"uh": true, "um": true, "hmm": true, "mm": true, "ah": true, "oh": true, "eh": true, "mhm": true, "huh": true}
)

// isStop reports whether an utterance opens with a stop word, as in "no wait stop".
// "top" and "stopped" count when they are the last word: that is how the sentence model
// tends to mishear a clipped "stop".
func isStop(s string) bool {
	ws := words(s)
	for i, w := range ws {
		if stopWords[w] || i == len(ws)-1 && (w == "top" || w == "stopped") {
			return true
		}
		if !leadIns[w] {
			return false
		}
	}
	return false
}

// OnlyStop reports whether a typed line says to stop, and no more.
func OnlyStop(s string) bool { return isStop(s) && isOnlyStop(s) }

// isOnlyStop reports whether nothing but the stop word was said. A single leftover word
// is the stop word misheard.
func isOnlyStop(s string) bool {
	ws := words(s)
	if len(ws) <= 1 {
		return true
	}
	for _, w := range ws {
		if !stopWords[w] && !leadIns[w] && w != "top" && w != "stopped" && w != "it" && w != "that" && w != "now" {
			return false
		}
	}
	return true
}

func meaningful(s string) bool {
	for _, w := range words(s) {
		if !fillers[w] {
			return true
		}
	}
	return false
}

// OpenMic opens a 16 kHz mono stream. source is one of Mics, a .wav file (played in real
// time, for testing), or empty for the default microphone.
func OpenMic(source string) (io.ReadCloser, error) {
	if strings.HasSuffix(source, ".wav") {
		f, err := os.Open(source)
		if err != nil {
			return nil, err
		}
		if _, err := f.Seek(44, io.SeekStart); err != nil {
			return nil, err
		}
		return &paced{f: f, start: time.Now()}, nil
	}
	return record(source)
}

type paced struct {
	f     io.ReadCloser
	start time.Time
	n     int
}

func (p *paced) Read(b []byte) (int, error) {
	n, err := p.f.Read(b[:min(len(b), frame*2)])
	p.n += n
	time.Sleep(time.Until(p.start.Add(time.Duration(p.n) * time.Second / (rate * 2))))
	return n, err
}
func (p *paced) Close() error { return p.f.Close() }
