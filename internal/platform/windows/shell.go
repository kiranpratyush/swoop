//go:build windows

package windows

import (
	"strings"
	"unsafe"

	win "golang.org/x/sys/windows"

	"swoop/internal/platform"
)

// Programs that carry out what is typed, and those that show them in a window.
var (
	shells   = map[string]bool{"cmd": true, "powershell": true, "pwsh": true, "bash": true, "wsl": true, "nu": true, "zsh": true, "fish": true}
	consoles = map[string]bool{"windowsterminal": true, "conhost": true, "openconsole": true, "mintty": true, "alacritty": true, "wezterm-gui": true}
)

// starters have shells below them that are not in their windows: whatever is opened from the
// Start menu or the taskbar is below Explorer, and a browser starts helpers through cmd.
var starters = map[string]bool{"explorer": true, "chrome": true, "msedge": true, "brave": true, "firefox": true, "opera": true, "vivaldi": true}

// Shell looks for a shell among the window's process and those below it.
func (*Windows) Shell(w platform.Window) bool {
	if shells[w.Class] || consoles[w.Class] {
		return true
	}
	if w.PID == 0 || starters[w.Class] {
		return false
	}
	snap, err := win.CreateToolhelp32Snapshot(win.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer win.CloseHandle(snap)
	parent, shell := map[uint32]uint32{}, []uint32{}
	e := win.ProcessEntry32{}
	e.Size = uint32(unsafe.Sizeof(e))
	for err := win.Process32First(snap, &e); err == nil; err = win.Process32Next(snap, &e) {
		parent[e.ProcessID] = e.ParentProcessID
		if shells[strings.TrimSuffix(strings.ToLower(win.UTF16ToString(e.ExeFile[:])), ".exe")] {
			shell = append(shell, e.ProcessID)
		}
	}
	for _, p := range shell {
		for n := 0; p != 0 && n < 64; n++ {
			if p == uint32(w.PID) {
				return true
			}
			p = parent[p]
		}
	}
	return false
}
