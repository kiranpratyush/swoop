package voice

import (
	"math/rand"
	"strings"
	"testing"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

// ghosts are what the second model makes of noise at any time.
var ghosts = map[string]bool{"i m sorry": true, "sorry": true, "yeah": true, "yes": true, "okay": true, "ok": true, "thank you": true, "bye": true, "oh": true, "hmm": true, "spotify": true, "you": true}

func ghost(s string) bool { return ghosts[strings.ReplaceAll(strings.Join(words(s), " "), "'", " ")] }

// Names on show help recognition, but favoured too strongly they are heard in noise and
// in place of what was said.
func TestHints(t *testing.T) {
	spk, err := speaker()
	if err != nil {
		t.Skip(err)
	}
	f, err := refiner()
	if err != nil || f == nil {
		t.Skip("no second model")
	}
	page := []string{"Artists", "Default", "Fundamentals", "Support", "Smooth", "Music", "Podcasts", "Playlists", "Library", "Albums", "Premium", "Home", "Search", "Radio", "Popular", "Cookies", "Privacy", "Download", "Volume", "Explore", "parseConfig", "UserService"}
	r, err := f.load(phrasesFor(page))
	if err != nil {
		t.Fatal(err)
	}
	was := f.r
	f.r = r
	defer func() { sherpa.DeleteOfflineRecognizer(f.r); f.r = was }()
	rnd := rand.New(rand.NewSource(1))
	names := map[string]bool{}
	for _, p := range append(page, base...) {
		names[strings.ToLower(p)] = true
	}
	for i := range 8 { // clatter
		a := make([]float32, rate)
		for j := range a {
			a[j] = float32(rnd.NormFloat64()*0.05) * float32((j/(400+i*300))%2)
		}
		if h := strings.Join(words(f.Hear(a, func() bool { return false })), " "); names[h] || h != "" && !ghost(h) {
			t.Errorf("heard %q in noise", h)
		}
	}
	wrong := 0
	for _, s := range []string{"scroll down", "delete this function", "minimize the explorer", "make it bigger", "press play", "go back", "expand this window", "call parse config", "open user service", "fmt dot print line hello"} {
		a := say(spk, s)
		for i := range a {
			a[i] = a[i]*0.6 + float32(rnd.NormFloat64()*0.02)
		}
		h := f.Hear(a, func() bool { return false })
		t.Logf("%s -> %s", s, h)
		got := " " + strings.Join(words(h), " ") + " "
		for n := range names {
			if strings.Contains(got, " "+n+" ") && !strings.Contains(" "+s+" ", " "+n+" ") && n != "fmt" && !strings.Contains(s, "parse") && !strings.Contains(s, "print") {
				t.Errorf("%q became %q", s, h)
				break
			}
		}
		if got != " "+s+" " {
			wrong++
		}
	}
	if wrong > 5 {
		t.Errorf("%d of 10 wrong", wrong)
	}
}
