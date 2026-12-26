package voice

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// Sound goes through PipeWire's own tools.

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

func pipewire(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, append([]string{"--raw", "--channels", "1", "--format", "s16"}, args...)...)
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	return c
}

func record(source string) (io.ReadCloser, error) {
	args := []string{"--rate", "16000", "--latency", "20ms"}
	if source != "" {
		args = append(args, "--target", source)
	}
	cmd := pipewire("pw-record", append(args, "-")...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("microphone: %w", err)
	}
	return &mic{out, cmd}, nil
}

type mic struct {
	io.ReadCloser
	cmd *exec.Cmd
}

func (m *mic) Close() error {
	m.cmd.Process.Kill()
	return m.cmd.Wait()
}

// play plays s16le mono until it is over or stop is closed.
func play(pcm []byte, hz int, stop <-chan struct{}) error {
	cmd := pipewire("pw-play", "--rate", strconv.Itoa(hz), "-")
	cmd.Stdin = bytes.NewReader(pcm)
	if err := cmd.Start(); err != nil {
		return err
	}
	over := make(chan struct{})
	defer close(over)
	go func() {
		select {
		case <-stop:
			cmd.Process.Kill()
		case <-over:
		}
	}()
	return cmd.Wait()
}
