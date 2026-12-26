package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClips(t *testing.T) {
	c := &clips{t.TempDir() + "/voice"}
	(*clips)(nil).add([]float32{1}, "x", "")
	c.add(nil, "x", "")
	if _, err := os.Stat(c.dir); err == nil {
		t.Error("made a folder for nothing")
	}
	c.add(make([]float32, 1600), "delete this function", "default error")
	wavs, _ := filepath.Glob(c.dir + "/*.wav")
	if len(wavs) != 1 {
		t.Fatal(wavs)
	}
	st, _ := os.Stat(wavs[0])
	if st.Size() != 44+3200 || st.Mode().Perm() != 0o600 {
		t.Error(st.Size(), st.Mode())
	}
	var b strings.Builder
	c.report(&b)
	if !strings.Contains(b.String(), "delete this function") || !strings.Contains(b.String(), "or: default error") {
		t.Error(b.String())
	}
}
