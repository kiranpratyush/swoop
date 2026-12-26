//go:build linux

package linux

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"swoop/internal/platform"
)

func ask(ctx context.Context, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	out, _ := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out))
}

func readFile(pattern string) string {
	m, _ := filepath.Glob(pattern)
	if len(m) == 0 {
		return ""
	}
	b, _ := os.ReadFile(m[0])
	return strings.TrimSpace(string(b))
}

// Status is gathered in some ten milliseconds.
func (l *Linux) Status() []string {
	if l.hypr == nil {
		return nil
	}
	parts := make([]string, 4)
	var wg sync.WaitGroup
	for i, f := range []func() string{
		func() string {
			return volumeText(ask(context.Background(), "wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@"))
		},
		func() string {
			now, _ := strconv.Atoi(readFile("/sys/class/backlight/*/brightness"))
			top, _ := strconv.Atoi(readFile("/sys/class/backlight/*/max_brightness"))
			if top == 0 {
				return ""
			}
			return fmt.Sprintf("laptop brightness %d%%", (now*100+top/2)/top)
		},
		func() string {
			c := readFile("/sys/class/power_supply/BAT*/capacity")
			if c == "" {
				return ""
			}
			return "battery " + c + "% " + strings.ToLower(readFile("/sys/class/power_supply/BAT*/status"))
		},
		func() string {
			if t := ask(context.Background(), "omarchy", "theme", "current"); t != "" {
				return "theme " + clip(t, 40)
			}
			return ""
		},
	} {
		wg.Go(func() { parts[i] = f() })
	}
	wg.Wait()
	return slices.DeleteFunc(parts, func(s string) bool { return s == "" })
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func volumeText(s string) string { // "Volume: 0.30 [MUTED]"
	n, ok := volume(s)
	if !ok {
		return ""
	}
	if strings.Contains(s, "MUTED") {
		return fmt.Sprintf("volume %d%%, muted", n)
	}
	return fmt.Sprintf("volume %d%%", n)
}

func volume(s string) (int, bool) {
	f := strings.Fields(s)
	if len(f) < 2 {
		return 0, false
	}
	v, err := strconv.ParseFloat(f[1], 64)
	return int(v*100 + 0.5), err == nil
}

// player is a program that plays media and lets others control it.
type player struct{ bus, app, status, title, artist string }

func (p player) String() string {
	if p.title == "" {
		return ""
	}
	s := fmt.Sprintf("media %s: %q", strings.ToLower(p.status), clip(p.title, 60))
	if p.artist != "" {
		s += " by " + clip(p.artist, 60)
	}
	return s + " (" + p.app + ")"
}

func property(bus, of string, into any) {
	iface, _, _ := strings.Cut(of, " ")
	name := of[len(iface)+1:]
	json.Unmarshal([]byte(ask(context.Background(), "busctl", "--user", "--json=short", "get-property", bus, "/org/mpris/MediaPlayer2", iface, name)), into)
}

// playing finds the player that is playing, or else one that could.
func playing() player {
	const mpris = "org.mpris.MediaPlayer2"
	var best player
	for _, l := range strings.Split(ask(context.Background(), "busctl", "--user", "list", "--no-legend"), "\n") {
		bus, _, _ := strings.Cut(l, " ")
		if !strings.HasPrefix(bus, mpris+".") {
			continue
		}
		var status, app struct{ Data string }
		var meta struct {
			Data map[string]struct{ Data json.RawMessage }
		}
		p := player{bus: bus}
		property(bus, mpris+".Player PlaybackStatus", &status)
		p.status = status.Data
		property(bus, mpris+" Identity", &app)
		p.app = app.Data
		property(bus, mpris+".Player Metadata", &meta)
		json.Unmarshal(meta.Data["xesam:title"].Data, &p.title)
		var by []string
		json.Unmarshal(meta.Data["xesam:artist"].Data, &by)
		p.artist = strings.Join(by, ", ")
		if best.bus == "" || p.status == "Playing" && best.status != "Playing" {
			best = p
		}
	}
	return best
}

func (l *Linux) Playing() string {
	if l.hypr == nil {
		return ""
	}
	return playing().String()
}

var mediaOps = map[string]string{"play": "Play", "resume": "Play", "pause": "Pause", "toggle": "PlayPause", "next": "Next", "previous": "Previous"}

// Media controls whatever plays, without its window, and says what came of it.
func (l *Linux) Media(ctx context.Context, op string) (string, error) {
	call := mediaOps[op]
	if call == "" {
		return "", platform.ErrUnsupported
	}
	p := playing()
	if p.bus == "" {
		return "", errors.New("nothing here plays media; open something that does first")
	}
	c := exec.CommandContext(ctx, "busctl", "--user", "call", p.bus, "/org/mpris/MediaPlayer2", "org.mpris.MediaPlayer2.Player", call)
	if out, err := c.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%s: %s", op, strings.TrimSpace(string(out)))
	}
	for range 12 { // until it has happened
		now := playing()
		switch {
		case call == "Play" && now.status == "Playing", call == "Pause" && now.status != "Playing",
			call == "PlayPause" && now.status != p.status, (call == "Next" || call == "Previous") && now.title != p.title:
			return "Now " + now.String(), nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("the player accepted %q but nothing changed: %s", op, playing())
}
