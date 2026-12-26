//go:build windows

package windows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	win "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"swoop/internal/platform"
)

func hex(c uint32) string { return fmt.Sprintf("#%06x", c&0xFFFFFF) }

// shell asks PowerShell, without a window. Scripts are fixed text, never a model's words.
func shell(ctx context.Context, script string) ([]byte, error) {
	c := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::UTF8;"+script)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c.Output()
}

// installed lists what the start menu has.
func installed() []platform.Program {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	b, err := shell(ctx, "ConvertTo-Json -Compress @(Get-StartApps | Select-Object Name,AppID)")
	if err != nil {
		return nil
	}
	return parseApps(b)
}

func parseApps(b []byte) (out []platform.Program) {
	var apps []struct{ Name, AppID string }
	json.Unmarshal(b, &apps)
	for _, a := range apps {
		if a.Name != "" && a.AppID != "" {
			out = append(out, platform.Program{ID: a.AppID, Name: a.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func open(what string) error {
	return win.ShellExecute(0, wide("open"), wide(what), nil, nil, win.SW_SHOWNORMAL)
}

// Launch starts one of the programs listed, and nothing else.
func (w *Windows) Launch(id string) error {
	for _, p := range w.programs() {
		if p.ID == id {
			return open(`shell:AppsFolder\` + id)
		}
	}
	return fmt.Errorf("no program %q", id)
}

func (*Windows) Browser() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\https\UserChoice`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	id, _, _ := k.GetStringValue("ProgId") // such as BraveHTML, MSEdgeHTM
	return id
}

func (*Windows) OpenURL(url string) error {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return errors.New("only http and https addresses")
	}
	return open(url)
}

func (*Windows) Show(file string) error {
	// Only what swoop makes: opening a file can also mean running it.
	switch strings.ToLower(filepath.Ext(file)) {
	case ".pptx", ".png", ".jpg", ".svg":
		return open(file)
	}
	return errors.New("this is not a kind of file to be shown")
}

func (*Windows) Status() []string {
	var out []string
	if v, muted, err := volume(); err == nil {
		s := fmt.Sprintf("volume %d%%", v)
		if muted {
			s += ", muted"
		}
		out = append(out, s)
	}
	var p struct {
		Line, Flag, Percent, Saver byte
		Left, Full                 uint32
	}
	if r, _, _ := powerStatus.Call(ptr(&p)); r != 0 && p.Percent <= 100 && p.Flag&128 == 0 {
		out = append(out, fmt.Sprintf("battery %d%% %s", p.Percent, map[bool]string{true: "plugged in", false: "discharging"}[p.Line == 1]))
	}
	return out
}

// Playing would need the Windows Runtime; the media keys work without knowing.
func (*Windows) Playing() string { return "" }

func (*Windows) Media(_ context.Context, op string) (string, error) {
	vk := map[string]uint16{"play": 0xB3, "resume": 0xB3, "pause": 0xB3, "toggle": 0xB3, "next": 0xB0, "previous": 0xB1}[op]
	if vk == 0 {
		return "", platform.ErrUnsupported
	}
	if err := errors.Join(press(vk, true), press(vk, false)); err != nil {
		return "", err
	}
	if vk == 0xB3 {
		return "Pressed the play/pause key, which switches between the two. Whether it plays now is not known.", nil
	}
	return "Pressed the media key for " + op + ".", nil
}

func (*Windows) Adjust(ctx context.Context, what, to string) error {
	n, err := strconv.Atoi(strings.TrimSuffix(to, "%"))
	exact := err == nil && n >= 0 && n <= 100
	switch {
	case what == "volume" && exact:
		return setVolume(n)
	case what == "volume":
		v, muted, err := volume()
		if err != nil {
			return err
		}
		switch to {
		case "up":
			return setVolume(min(100, v+5))
		case "down":
			return setVolume(max(0, v-5))
		case "mute":
			return mute(!muted)
		}
	case what == "brightness" && (exact || to == "up" || to == "down"):
		level := strconv.Itoa(n)
		if !exact {
			level = "[Math]::Min(100,[Math]::Max(5,(Get-CimInstance -Namespace root/WMI -ClassName WmiMonitorBrightness).CurrentBrightness" + map[string]string{"up": "+10", "down": "-10"}[to] + "))"
		}
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		_, err := shell(ctx, "$ErrorActionPreference='Stop'; $b="+level+"; Get-CimInstance -Namespace root/WMI -ClassName WmiMonitorBrightnessMethods | Invoke-CimMethod -MethodName WmiSetBrightness -Arguments @{Timeout=1;Brightness=[byte]$b}")
		if err != nil {
			return errors.New("this screen does not let programs set its brightness")
		}
		return nil
	}
	return platform.ErrUnsupported
}

// object is a COM object: a pointer to its table of methods.
type object struct{ methods *[32]uintptr }

func (o *object) call(method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(r) < 0 {
		return fmt.Errorf("sound: %w", syscall.Errno(r))
	}
	return nil
}

func (o *object) release() { o.call(2) }

func guid(s string) *win.GUID { g, _ := win.GUIDFromString(s); return &g }

// endpoint runs f with the volume control of the speakers in use.
func endpoint(f func(v *object) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := win.CoInitializeEx(0, win.COINIT_MULTITHREADED); err == nil || errors.Is(err, syscall.Errno(1)) {
		defer win.CoUninitialize()
	}
	var devices, device, control *object
	const anywhere = 23
	r, _, _ := createInstance.Call(ptr(guid("{BCDE0395-E52F-467C-8E3D-C4579291692E}")), 0, anywhere, ptr(guid("{A95664D2-9614-4F35-A746-DE8DB63617E6}")), ptr(&devices))
	if int32(r) < 0 {
		return fmt.Errorf("sound: %w", syscall.Errno(r))
	}
	defer devices.release()
	if err := devices.call(4, 0, 1, ptr(&device)); err != nil { // GetDefaultAudioEndpoint
		return err
	}
	defer device.release()
	if err := device.call(3, ptr(guid("{5CDF2C82-841E-4546-9722-0CF74078229A}")), anywhere, 0, ptr(&control)); err != nil { // Activate
		return err
	}
	defer control.release()
	return f(control)
}

func volume() (percent int, muted bool, err error) {
	err = endpoint(func(v *object) error {
		var level float32
		var off int32
		if err := v.call(9, ptr(&level)); err != nil {
			return err
		}
		percent = int(level*100 + 0.5)
		err := v.call(15, ptr(&off))
		muted = off != 0
		return err
	})
	return
}

func setVolume(percent int) error {
	return endpoint(func(v *object) error { return v.call(7, uintptr(math.Float32bits(float32(percent)/100)), 0) })
}

func mute(on bool) error {
	return endpoint(func(v *object) error {
		n := uintptr(0)
		if on {
			n = 1
		}
		return v.call(14, n, 0)
	})
}
