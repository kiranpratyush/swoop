package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"swoop/internal/dirs"
)

func tether(c *exec.Cmd) error {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	return c.Start()
}

func kill(c *exec.Cmd) {
	if c.Process != nil {
		syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	}
}

func pidFile() string { return filepath.Join(dirs.Private(), "swoop.pid") }

// signals that carry the words; an interrupt from the terminal means stop as well.
var signals = map[string]syscall.Signal{Stop: syscall.SIGINT, Mute: syscall.SIGUSR1, Type: syscall.SIGUSR2}

func tell(word string) error {
	b, err := os.ReadFile(pidFile())
	if err != nil {
		return errors.New("swoop is not running")
	}
	pid, err := strconv.Atoi(string(b))
	if err != nil || pid <= 1 {
		return errors.New("bad pid file")
	}
	// Guard against a stale file whose pid now belongs to something else.
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil || !strings.HasPrefix(filepath.Base(exe), "swoop") {
		return errors.New("swoop is not running")
	}
	return syscall.Kill(pid, signals[word])
}

func listen(heard func(string)) (func(), error) {
	if err := os.WriteFile(pidFile(), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return nil, err
	}
	c := make(chan os.Signal, 4)
	signal.Notify(c, syscall.SIGINT, syscall.SIGTERM, syscall.SIGUSR1, syscall.SIGUSR2)
	go func() {
		for s := range c {
			switch s {
			case syscall.SIGUSR1:
				heard(Mute)
			case syscall.SIGUSR2:
				heard(Type)
			default:
				heard(Stop)
			}
		}
	}()
	return func() { signal.Stop(c); os.Remove(pidFile()) }, nil
}
