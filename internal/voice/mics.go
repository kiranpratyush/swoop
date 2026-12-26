package voice

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Mic is a PipeWire input and how loud it was when probed.
type Mic struct {
	Name, Label string
	Peak        float64
}

// dead is the level below which an input carries no signal at all. Even a quiet room
// is ten times louder; an empty jack or a switched-off mic gives only the last bit.
const dead = 0.0003

func (m Mic) Dead() bool { return m.Peak < dead }

// Mics lists inputs, external ones first: on a docked laptop those are nearer the user.
func Mics() ([]Mic, error) {
	out, err := exec.Command("pactl", "list", "sources").Output()
	if err != nil {
		return nil, fmt.Errorf("listing microphones: %w", err)
	}
	return parseMics(string(out)), nil
}

func parseMics(s string) []Mic {
	var usb, rest []Mic
	for _, block := range strings.Split(s, "Source #")[1:] {
		var m Mic
		for _, l := range strings.Split(block, "\n") {
			l = strings.TrimSpace(l)
			if v, ok := strings.CutPrefix(l, "Name: "); ok {
				m.Name = v
			} else if v, ok := strings.CutPrefix(l, "Description: "); ok {
				m.Label = v
			}
		}
		switch {
		case m.Name == "" || strings.HasSuffix(m.Name, ".monitor"):
		case strings.Contains(m.Name, ".usb-") || strings.HasPrefix(m.Name, "bluez"):
			usb = append(usb, m)
		default:
			rest = append(rest, m)
		}
	}
	return append(usb, rest...)
}

// peak listens briefly and returns the loudest 20ms. Nothing is kept.
func peak(source string, d time.Duration) float64 {
	mic, err := OpenMic(source)
	if err != nil {
		return 0
	}
	stop := time.AfterFunc(d, func() { mic.Close() })
	defer stop.Stop()
	buf, top := make([]byte, frame*2), 0.0
	for n := 0; ; n++ {
		if _, err := io.ReadFull(mic, buf); err != nil {
			return top
		}
		if n < 5 {
			continue // inputs click as they power up
		}
		var sum float64
		for i := 0; i < len(buf); i += 2 {
			v := float64(int16(binary.LittleEndian.Uint16(buf[i:]))) / 32768
			sum += v * v
		}
		top = max(top, sum/frame)
	}
}

// Probe measures every microphone at once.
func Probe() ([]Mic, error) {
	ms, err := Mics()
	var wg sync.WaitGroup
	for i := range ms {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ms[i].Peak = math.Sqrt(peak(ms[i].Name, 1500*time.Millisecond))
		}()
	}
	wg.Wait()
	return ms, err
}

// Find matches a microphone by any part of its name or label.
func Find(ms []Mic, want string) (Mic, error) {
	for _, m := range ms {
		if strings.Contains(strings.ToLower(m.Name+" "+m.Label), strings.ToLower(want)) {
			return m, nil
		}
	}
	return Mic{}, fmt.Errorf("no microphone matches %q: run swoop mics", want)
}

// PickMic decides what to listen to: what was asked for, else the saved choice, else
// the system default, unless that is dead and another input is not. note explains
// anything the user would not expect.
func PickMic(want string) (source, note string, err error) {
	if strings.HasSuffix(want, ".wav") {
		return want, "", nil
	}
	if want == "" {
		want = SavedMic()
	}
	if want != "" {
		ms, err := Mics()
		if err != nil {
			return "", "", err
		}
		m, err := Find(ms, want)
		return m.Name, "Microphone: " + m.Label, err
	}
	if math.Sqrt(peak("", 900*time.Millisecond)) >= dead {
		return "", "", nil
	}
	ms, err := Probe()
	if err != nil {
		return "", "", err
	}
	for _, m := range ms {
		if !m.Dead() {
			return m.Name, fmt.Sprintf("Your default microphone is silent, so I am using %q. To choose: swoop mics", m.Label), nil
		}
	}
	return "", "", errors.New("no microphone is picking up any sound: check that one is plugged in and switched on")
}

func micFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "swoop", "mic")
}

func SavedMic() string {
	b, _ := os.ReadFile(micFile())
	return strings.TrimSpace(string(b))
}

// SaveMic remembers a microphone; an empty name goes back to choosing automatically.
func SaveMic(name string) error {
	if name == "" {
		if err := os.Remove(micFile()); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(micFile()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(micFile(), []byte(name+"\n"), 0o644)
}
