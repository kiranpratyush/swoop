// Package proc hides how operating systems differ in handling processes.
package proc

import (
	"os"
	"os/exec"
	"slices"
)

// Tether makes a command end with swoop, however swoop ends, together with whatever it
// starts itself. Call it in place of c.Start.
func Tether(c *exec.Cmd) error { return tether(c) }

// Kill ends a tethered command and what it started, without waiting for them.
func Kill(c *exec.Cmd) { kill(c) }

// Ancestry lists this process and those it was started from, nearest first.
func Ancestry() []int {
	parent := parents()
	var out []int
	for pid := os.Getpid(); pid > 1 && !slices.Contains(out, pid); pid = parent(pid) {
		out = append(out, pid)
	}
	return out
}

// Words that a running swoop listens to, sent by "swoop stop" and the like.
const (
	Stop = "stop"
	Mute = "mute"
	Type = "type"
	Halt = "halt" // ends the work, but not swoop
)

// Tell sends a word to the running swoop.
func Tell(word string) error { return tell(word) }

// Listen reports the words told to this process, until the returned function is called.
func Listen(heard func(word string)) (close func(), err error) { return listen(heard) }
