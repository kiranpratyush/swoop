package proc

import (
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestTether(t *testing.T) {
	c := exec.Command("sleep", "30")
	if runtime.GOOS == "windows" {
		c = exec.Command("ping", "-n", "30", "127.0.0.1")
	}
	if err := Tether(c); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	Kill(c)
	c.Wait()
	if time.Since(t0) > 5*time.Second {
		t.Error("it went on")
	}
}

func TestWords(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("elsewhere only a program called swoop is told; the end-to-end tests do that")
	}
	heard := make(chan string, 4)
	quit, err := Listen(func(w string) { heard <- w })
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{Mute, Type, Halt, Trust, Stop} {
		if err := Tell(w); err != nil {
			t.Fatal(err)
		}
		if got := <-heard; got != w {
			t.Errorf("told %s, heard %s", w, got)
		}
	}
	quit()
}
