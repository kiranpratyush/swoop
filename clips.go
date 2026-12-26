package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"swoop/internal/voice"
)

// clips keeps what was said, as sound and as understood. It only exists when the user
// turned recording on, never leaves the machine, and holds the last keepClips of them.
type clips struct{ dir string }

const keepClips = 500

func openClips() *clips {
	return &clips{filepath.Join(filepath.Dir(openHistory().path), "voice")}
}

type clip struct {
	File  string `json:"file"`
	Heard string `json:"heard"`
	Alt   string `json:"alt,omitempty"`
}

func (c *clips) add(audio []float32, heard, alt string) {
	if c == nil || len(audio) == 0 || os.MkdirAll(c.dir, 0o700) != nil {
		return
	}
	name := time.Now().Format("20060102-150405.000")
	pcm := voice.PCM(audio)
	var b bytes.Buffer
	b.WriteString("RIFF")
	for _, v := range []any{uint32(36 + len(pcm)), []byte("WAVEfmt "), uint32(16), uint16(1), uint16(1), uint32(16000), uint32(32000), uint16(2), uint16(16), []byte("data"), uint32(len(pcm))} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.Write(pcm)
	if os.WriteFile(filepath.Join(c.dir, name+".wav"), b.Bytes(), 0o600) != nil {
		return
	}
	j, _ := json.Marshal(clip{name + ".wav", heard, alt})
	os.WriteFile(filepath.Join(c.dir, name+".json"), j, 0o600)
	files, _ := filepath.Glob(c.dir + "/*.json")
	slices.Sort(files)
	for _, f := range files[:max(0, len(files)-keepClips)] {
		os.Remove(f)
		os.Remove(strings.TrimSuffix(f, ".json") + ".wav")
	}
}

func (c *clips) report(w io.Writer) error {
	files, _ := filepath.Glob(c.dir + "/*.json")
	slices.Sort(files)
	if len(files) == 0 {
		fmt.Fprintln(w, "No recordings. Turn them on with -record, or with record = true in the settings file.")
		return nil
	}
	for _, f := range files {
		var x clip
		b, _ := os.ReadFile(f)
		if json.Unmarshal(b, &x) != nil {
			continue
		}
		fmt.Fprintf(w, "%s  %s\n", x.File, x.Heard)
		if x.Alt != "" {
			fmt.Fprintf(w, "%25s%s\n", "or: ", x.Alt)
		}
	}
	fmt.Fprintf(w, "\n%d recordings in %s, on this machine only. Delete that folder to be rid of them.\n", len(files), c.dir)
	return nil
}
