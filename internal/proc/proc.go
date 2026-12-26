// Package proc hides how operating systems differ in handling processes.
package proc

import "os/exec"

// Tether makes a command end with swoop, however swoop ends, together with whatever it
// starts itself. Call it in place of c.Start.
func Tether(c *exec.Cmd) error { return tether(c) }

// Kill ends a tethered command and what it started, without waiting for them.
func Kill(c *exec.Cmd) { kill(c) }

// Words that a running swoop listens to, sent by "swoop stop" and "swoop mute".
const (
	Stop = "stop"
	Mute = "mute"
)

// Tell sends a word to the running swoop.
func Tell(word string) error { return tell(word) }

// Listen reports the words told to this process, until the returned function is called.
func Listen(heard func(word string)) (close func(), err error) { return listen(heard) }

// Private is a directory for files that no other user may see and that need not last.
func Private() string { return private() }
