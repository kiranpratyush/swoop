//go:build linux

package linux

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"swoop/internal/platform"
)

// process is what matters here of a process.
type process struct{ parent, tty int }

// Shell looks for a process below the window's that has a terminal the window itself does
// not have: that is what a terminal emulator gives to a shell. It goes by that rather than
// by names, as any program can have a terminal in it, and a window can be called anything.
func (*Linux) Shell(w platform.Window) bool {
	if w.PID <= 0 {
		return false
	}
	all := map[int]process{}
	files, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(f)))
		all[pid] = parse(string(b))
	}
	return shellBelow(all, w.PID)
}

// parse reads /proc/PID/stat: "pid (name) state parent group session tty ...". The name may
// hold anything, brackets too.
func parse(stat string) (p process) {
	fmt.Sscanf(stat[strings.LastIndexByte(stat, ')')+1:], " %s %d %d %d %d", new(string), &p.parent, new(int), new(int), &p.tty)
	return p
}

func shellBelow(all map[int]process, window int) bool {
	const pts, last = 136, 143 // the major numbers of pseudo terminals
	for pid, p := range all {
		if major := p.tty >> 8 & 0xfff; major < pts || major > last || p.tty == all[window].tty {
			continue
		}
		for n := 0; pid > 1 && n < 64; n++ {
			if pid == window {
				return true
			}
			pid = all[pid].parent
		}
	}
	return false
}
