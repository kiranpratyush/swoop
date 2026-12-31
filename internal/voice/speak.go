package voice

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

// Speaker says replies aloud with a local voice.
type Speaker struct {
	tts *sherpa.OfflineTts

	mu    sync.Mutex
	gen   int           // bumped by every Say and Quiet; older speech gives up
	stop  chan struct{} // closed to end what is being said
	until time.Time     // our voice may still be in the room until then
}

// LoadSpeaker loads the first of the Piper voices that is installed, or the usual one.
func LoadSpeaker(voices ...string) (*Speaker, error) {
	id := VoiceID
	for _, v := range voices {
		if _, err := os.Stat(filepath.Join(ModelDir(), v)); err == nil {
			id = v
			break
		}
	}
	dir := filepath.Join(ModelDir(), id)
	t := sherpa.NewOfflineTts(&sherpa.OfflineTtsConfig{Model: sherpa.OfflineTtsModelConfig{
		Vits: sherpa.OfflineTtsVitsModelConfig{
			Model:  filepath.Join(dir, strings.TrimPrefix(id, "vits-piper-")+".onnx"),
			Tokens: filepath.Join(dir, "tokens.txt"), DataDir: filepath.Join(dir, "espeak-ng-data"),
			NoiseScale: 0.667, NoiseScaleW: 0.8, LengthScale: 1,
		},
		NumThreads: 4, Provider: "cpu",
	}, MaxNumSentences: 1})
	if t == nil {
		return nil, errors.New("could not load the voice: run swoop setup voice")
	}
	return &Speaker{tts: t}, nil
}

// Synth renders text to mono samples.
func (s *Speaker) Synth(text string) ([]float32, int) {
	a := s.tts.Generate(text, 0, 1.1)
	if a == nil {
		return nil, 0
	}
	return a.Samples, a.SampleRate
}

// Say speaks in the background, replacing anything still being said.
func (s *Speaker) Say(text string) {
	text = strings.TrimSpace(strings.NewReplacer("*", "", "`", "", "#", "").Replace(text))
	if text == "" {
		return
	}
	s.Quiet()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()
	go func() {
		samples, hz := s.Synth(text)
		if len(samples) == 0 {
			return
		}
		s.mu.Lock()
		if s.gen != gen {
			s.mu.Unlock()
			return
		}
		stop := make(chan struct{})
		s.stop = stop
		s.until = time.Now().Add(time.Duration(len(samples))*time.Second/time.Duration(hz) + 500*time.Millisecond)
		s.mu.Unlock()
		play(PCM(samples), hz, stop)
	}()
}

// Quiet stops speaking at once.
func (s *Speaker) Quiet() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gen++
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
		s.until = time.Now().Add(250 * time.Millisecond)
	}
}

// Speaking reports whether our own voice may be reaching the microphone.
func (s *Speaker) Speaking() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.until)
}

// WAV is a sound file of what the microphone heard.
func WAV(samples []float32) []byte {
	pcm := PCM(samples)
	var b bytes.Buffer
	b.WriteString("RIFF")
	for _, v := range []any{uint32(36 + len(pcm)), []byte("WAVEfmt "), uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16), []byte("data"), uint32(len(pcm))} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.Write(pcm)
	return b.Bytes()
}

// PCM converts samples to s16le.
func PCM(samples []float32) []byte {
	b := make([]byte, 0, len(samples)*2)
	for _, v := range samples {
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(max(-1, min(1, v))*32767)))
	}
	return b
}
