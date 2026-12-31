package voice

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStopWords(t *testing.T) {
	for s, want := range map[string]bool{"Stop.": true, "no wait, stop": true, "Cancel that": true, "stop the music": true,
		"okay top": true, "top": true, "top of the page": false, "open the bus stop page": false, "": false, "wait": false} {
		if isStop(s) != want {
			t.Errorf("isStop(%q) = %v", s, !want)
		}
	}
	if isOnlyStop("stop the music") || !isOnlyStop("okay stop it now") {
		t.Error("isOnlyStop")
	}
	if meaningful("Uh, um.") || !meaningful("yes") {
		t.Error("meaningful")
	}
}

// say renders text at 16 kHz with silence and faint room noise around it.
func say(s *Speaker, text string) []float32 {
	in, hz := s.Synth(text)
	out := make([]float32, rate*4/10)
	for i := 0; ; i++ {
		p := float64(i) * float64(hz) / rate
		j := int(p)
		if j+1 >= len(in) {
			break
		}
		f := float32(p - float64(j))
		out = append(out, in[j]*(1-f)+in[j+1]*f)
	}
	out = append(out, make([]float32, rate*13/10)...)
	for i := range out {
		out[i] = out[i]*0.5 + (rand.Float32()-0.5)*0.002
	}
	return out
}

// TestSpeechRoundTrip checks accuracy and speed on synthetic speech, so it shows the
// pipeline works rather than how well it copes with a real voice in a real room.
func TestSpeechRoundTrip(t *testing.T) {
	models := []string{DefaultID}
	if m := os.Getenv("SWOOP_ASR"); m != "" {
		models = strings.Split(m, ",")
	}
	spk, err := speaker()
	if err != nil {
		t.Skip(err)
	}
	for _, id := range models {
		rec, err := recogniser()
		if id != DefaultID {
			rec, err = LoadRecognizer(id)
		}
		if err != nil {
			t.Skip(err)
		}
		var audio []float32
		lines := []string{"Open the browser and search for flights to Tokyo.", "Click the submit button.", "Okay, stop."}
		var heardStop time.Duration
		for _, l := range lines {
			audio = append(audio, say(spk, l)...)
		}
		pcm := PCM(audio)
		l := &Listener{Rec: rec, EndSilence: 400 * time.Millisecond}
		var finals, stops []string
		partials := 0
		t0 := time.Now()
		if err := l.Listen(bytes.NewReader(pcm), func(e Event) {
			switch e.Kind {
			case Final:
				finals = append(finals, e.Text)
			case Stop:
				stops, heardStop = append(stops, e.Text), e.Lag
			case Partial:
				partials++
			}
		}); err != nil {
			t.Fatal(err)
		}
		took, long := time.Since(t0), time.Duration(len(audio))*time.Second/rate
		t.Logf("%s: %.1fs of audio in %.2fs (%.2fx real time), %d partials, finals %q, stops %q (%v after the word)", id, long.Seconds(), took.Seconds(), took.Seconds()/long.Seconds(), partials, finals, stops, heardStop)
		if len(finals) != 2 || len(stops) != 1 {
			t.Errorf("want 2 finals and 1 stop")
			continue
		}
		for i := range finals {
			if !slices.Equal(words(finals[i]), words(lines[i])) {
				t.Errorf("heard %q, said %q", finals[i], lines[i])
			}
		}
		if took > long/2 {
			t.Errorf("recognition is too slow to keep up comfortably")
		}
		// Our own voice must not become a command, but "stop" still has to work.
		finals, stops = nil, nil
		l.Echo = func() bool { return true }
		l.Listen(bytes.NewReader(pcm), func(e Event) {
			if e.Kind == Stop {
				stops = append(stops, e.Text)
			} else {
				finals = append(finals, e.Text)
			}
		})
		if len(finals) != 0 || len(stops) != 1 {
			t.Errorf("while speaking: finals %q, stops %q", finals, stops)
		}
	}
}

// The models take gigabytes, so the tests share them.
var (
	speaker    = sync.OnceValues(func() (*Speaker, error) { return LoadSpeaker(ClearID) })
	recogniser = sync.OnceValues(func() (*Recognizer, error) { return LoadRecognizer(DefaultID) })
	refiner    = sync.OnceValues(loadRefiner)
)

// holds tells whether something is so with a voice that says a line a little differently
// each time, and is now and then misheard: at once, or else in both of two further tries.
// What is really broken fails every time.
func holds(try func() bool) bool { return try() || try() && try() }

// TestStopSpotting measures the word that matters most: caught alone, not invented.
func TestStopSpotting(t *testing.T) {
	spk, err := speaker()
	if err != nil {
		t.Skip(err)
	}
	rec, err := recogniser()
	if err != nil {
		t.Skip(err)
	}
	stops := func(text string) (n int, lag time.Duration) {
		l := &Listener{Rec: rec, EndSilence: 400 * time.Millisecond}
		l.Listen(bytes.NewReader(PCM(say(spk, text))), func(e Event) {
			if e.Kind == Stop {
				n, lag = n+1, e.Lag
			}
		})
		return
	}
	caught, total := 0, 0
	for _, s := range []string{"Stop it.", "Cancel.", "No, wait, stop.", "Okay stop.", "Stop stop stop!", "Please stop now."} {
		n, lag := stops(s)
		t.Logf("%-20q stops %d, %v after the end of speech", s, n, lag)
		total++
		caught += min(n, 1)
	}
	if caught < total-1 {
		t.Errorf("caught %d of %d", caught, total)
	}
	// A clipped one-word "stop" is the hard case. With the clearest voice 37 of 40 are caught,
	// with the one that CI has 8 to 10 of 12, so this only tells working from broken.
	alone := 0
	phrase := 0
	for range 12 {
		n, _ := stops("Stop!")
		alone += min(n, 1)
		n, _ = stops("Okay, stop!")
		phrase += min(n, 1)
	}
	t.Logf("caught %d of 12 alone, %d of 12 as \"okay, stop\"", alone, phrase)
	if phrase < 10 {
		t.Errorf("\"okay, stop\" was caught only %d times in 12", phrase)
	}
	if alone < 6 {
		t.Errorf("a lone stop was caught only %d times in 12", alone)
	}
	for _, s := range []string{"Open the shop page and scroll to the top.", "Can you sell the old laptop on the store?", "Type hello world and press enter."} {
		if !holds(func() bool { n, _ := stops(s); return n == 0 }) {
			t.Errorf("false stop in %q", s)
		}
	}
}

// TestPauseBeforeSpeech guards against losing words that start just as an idle
// recogniser would time out, which used to happen after about 2.4s of silence.
func TestPauseBeforeSpeech(t *testing.T) {
	spk, err := speaker()
	if err != nil {
		t.Skip(err)
	}
	rec, err := recogniser()
	if err != nil {
		t.Skip(err)
	}
	const line = "Scroll down the page."
	for gap := 1600; gap <= 3200; gap += 200 {
		if !holds(func() bool {
			audio := append(say(spk, "Open the browser."), make([]float32, max(0, rate*(gap-1700)/1000))...)
			audio = append(audio, say(spk, line)...)
			var finals []string
			l := &Listener{Rec: rec, EndSilence: 400 * time.Millisecond}
			l.Listen(bytes.NewReader(PCM(audio)), func(e Event) {
				if e.Kind == Final {
					finals = append(finals, e.Text)
				}
			})
			// One misheard word is the model's business; a missing sentence is ours.
			ok := len(finals) == 2 && strings.Contains(finals[1], "down the page")
			if !ok {
				t.Logf("%dms pause: heard %q", gap, finals)
			}
			return ok
		}) {
			t.Errorf("%dms pause: words are lost", gap)
		}
	}
}

// TestNoisyMicrophone uses the background level of a real high-gain webcam mic: a pause
// must still end the sentence promptly.
func TestNoisyMicrophone(t *testing.T) {
	spk, err := speaker()
	if err != nil {
		t.Skip(err)
	}
	rec, err := recogniser()
	if err != nil {
		t.Skip(err)
	}
	audio := append(make([]float32, rate), say(spk, "Open the browser and scroll down.")...)
	audio = append(audio, say(spk, "Then click the first result.")...)
	for i := range audio {
		audio[i] = audio[i]*1.6 + float32(rand.NormFloat64()*0.03)
	}
	var finals []Event
	l := &Listener{Rec: rec, EndSilence: 400 * time.Millisecond}
	l.Listen(bytes.NewReader(PCM(audio)), func(e Event) {
		if e.Kind == Final {
			finals = append(finals, e)
		}
	})
	t.Logf("%+v", finals)
	if len(finals) != 2 {
		t.Fatalf("want 2 sentences")
	}
	for _, e := range finals {
		if e.Lag < 400*time.Millisecond || e.Lag > time.Second {
			t.Errorf("%q ended after %v", e.Text, e.Lag)
		}
	}
}

func TestUnfinished(t *testing.T) {
	for s, want := range map[string]bool{"go to line": true, "fmt dot print line": false, "undo that": false, "new line": false, "a function called": true, "write a function that": true, "save the file": false, "Okay, can you": true, "thank you": false, "go to my Spotify and change the": true, "play the next one": false, "Yeah, I": true, "": false} {
		if unfinished(s) != want {
			t.Errorf("unfinished(%q) = %v", s, !want)
		}
	}
}

// TestHesitation speaks sentences with a pause for thought in them, and a command after one.
func TestHesitation(t *testing.T) {
	spk, err := speaker()
	if err != nil {
		t.Skip(err)
	}
	rec, err := recogniser()
	if err != nil {
		t.Skip(err)
	}
	second, err := refiner()
	if err != nil || second == nil {
		t.Skip("no second model", err)
	}
	speech := func(s string) []float32 { // without the silence around it
		a := say(spk, s)
		loud := func(v float32) bool { return v > 0.02 || v < -0.02 }
		from := slices.IndexFunc(a, loud)
		to := len(a)
		for ; !loud(a[to-1]); to-- {
		}
		return a[from:to]
	}
	pause := func(ms int) []float32 { return make([]float32, rate*ms/1000) }
	type line struct {
		a   string
		gap int
		b   string
	}
	lines := []line{
		{"Open LinkedIn and search for remote software jobs", 600, "mostly in India."},
		{"Search for jobs", 600, "posted five days back."},
		{"Okay, can you", 1500, "close that window?"},
		{"Open the browser and search for", 1500, "cheap flights."},
	}
	hear := func(x line, patience time.Duration) (sentences int, lag time.Duration) {
		audio := slices.Concat(pause(500), speech(x.a), pause(x.gap), speech(x.b), pause(2500))
		l := &Listener{Rec: rec, Second: second, EndSilence: 400 * time.Millisecond, Patience: patience, Ready: func(string) bool { return false }}
		l.Listen(&paced{f: io.NopCloser(bytes.NewReader(PCM(audio))), start: time.Now()}, func(e Event) {
			if e.Kind == Final {
				sentences++
				lag = max(lag, e.Lag)
				t.Logf("patience %v: %q after %v", patience, e.Text, e.Lag.Round(time.Millisecond))
			}
		})
		return
	}
	hasty := make(chan int)
	go func() {
		all := 0
		for _, x := range lines {
			n, _ := hear(x, 0)
			all += n
		}
		hasty <- all
	}()
	for _, x := range lines {
		if !holds(func() bool {
			n, lag := hear(x, 800*time.Millisecond)
			return n == 1 && lag <= 1500*time.Millisecond
		}) {
			t.Errorf("%q, a pause, %q: not heard as one sentence in time", x.a, x.b)
		}
	}
	if n := <-hasty; n < 6 {
		t.Errorf("%d sentences without patience: this test shows nothing", n)
	}
}

// sure hears the same in everything, as the second model hears words in songs.
type sure string

func (s sure) Hear([]float32, func() bool) string { return string(s) }
func (sure) Expect([]string)                      {}

// What only the second model hears was not said to swoop.
func TestOnlySecondHears(t *testing.T) {
	rec, err := recogniser()
	if err != nil {
		t.Skip(err)
	}
	hear := func(audio []float32, second string) (finals []Event) {
		l := &Listener{Rec: rec, EndSilence: 400 * time.Millisecond, Second: sure(second)}
		l.Listen(bytes.NewReader(PCM(audio)), func(e Event) {
			if e.Kind == Final {
				finals = append(finals, e)
			}
		})
		return finals
	}
	audio := make([]float32, 3*rate)
	for i := rate; i < 2*rate; i++ {
		audio[i] = float32(rand.NormFloat64() * 0.05)
	}
	if f := hear(audio, "Death of me."); len(f) != 0 {
		t.Errorf("took a song for a request: %+v", f)
	}
	spk, err := speaker()
	if err != nil {
		t.Skip(err)
	}
	if f := hear(say(spk, "Scroll down a little."), "Scroll down a little."); len(f) != 1 {
		t.Errorf("want what both hear: %+v", f)
	}
}

func TestChoose(t *testing.T) {
	for _, x := range []struct {
		text, better string
		command      bool
		best, alt    string
	}{
		{"Which Avengers movie", "Which Windows movie?", false, "Which Avengers movie", "Which Windows movie?"},
		{"Okay, scroll", "Okay, scroll up.", false, "Okay, scroll up.", "Okay, scroll"},
		{"close it", "Close it.", false, "Close it.", ""},
		{"if air is not nil", "If err is not nil.", true, "If err is not nil.", "if air is not nil"},
		{"", "Undo.", true, "Undo.", ""},
	} {
		if best, alt := choose(x.text, x.better, x.command); best != x.best || alt != x.alt {
			t.Errorf("choose(%q, %q, %v) = %q, %q", x.text, x.better, x.command, best, alt)
		}
	}
}
