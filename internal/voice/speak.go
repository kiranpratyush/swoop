package voice

import (
	"encoding/binary"
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go-linux"
)

// Speaker says replies aloud with a local voice.
type Speaker struct {
	tts *sherpa.OfflineTts

	mu    sync.Mutex
	gen   int // bumped by every Say and Quiet; older speech gives up
	cmd   *exec.Cmd
	until time.Time // our voice may still be in the room until then
}

func LoadSpeaker() (*Speaker, error) {
	dir := filepath.Join(ModelDir(), VoiceID)
	t := sherpa.NewOfflineTts(&sherpa.OfflineTtsConfig{Model: sherpa.OfflineTtsModelConfig{
		Vits: sherpa.OfflineTtsVitsModelConfig{
			Model:  filepath.Join(dir, "en_US-lessac-medium.onnx"),
			Tokens: filepath.Join(dir, "tokens.txt"), DataDir: filepath.Join(dir, "espeak-ng-data"),
			NoiseScale: 0.667, NoiseScaleW: 0.8, LengthScale: 1,
		},
		NumThreads: 4, Provider: "cpu",
	}, MaxNumSentences: 1})
	if t == nil {
		return nil, errors.New("could not load the voice: run ./setup-voice.sh")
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
		cmd := exec.Command("pw-play", "--raw", "--rate", strconv.Itoa(hz), "--channels", "1", "--format", "s16", "-")
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		in, err := cmd.StdinPipe()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.gen != gen || cmd.Start() != nil {
			s.mu.Unlock()
			return
		}
		s.cmd = cmd
		s.until = time.Now().Add(time.Duration(len(samples))*time.Second/time.Duration(hz) + 500*time.Millisecond)
		s.mu.Unlock()
		in.Write(PCM(samples))
		in.Close()
		cmd.Wait()
	}()
}

// Quiet stops speaking at once.
func (s *Speaker) Quiet() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gen++
	if s.cmd != nil {
		s.cmd.Process.Kill()
		s.cmd = nil
		s.until = time.Now().Add(250 * time.Millisecond)
	}
}

// Speaking reports whether our own voice may be reaching the microphone.
func (s *Speaker) Speaking() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.until)
}

// PCM converts samples to s16le.
func PCM(samples []float32) []byte {
	b := make([]byte, 0, len(samples)*2)
	for _, v := range samples {
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(max(-1, min(1, v))*32767)))
	}
	return b
}
