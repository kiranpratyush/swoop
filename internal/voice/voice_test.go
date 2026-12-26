package voice

import (
	"bytes"
	"math/rand"
	"os"
	"slices"
	"strings"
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
	spk, err := LoadSpeaker()
	if err != nil {
		t.Skip(err)
	}
	for _, id := range models {
		rec, err := LoadRecognizer(id)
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

// TestStopSpotting measures the word that matters most: caught alone, not invented.
func TestStopSpotting(t *testing.T) {
	spk, err := LoadSpeaker()
	if err != nil {
		t.Skip(err)
	}
	rec, err := LoadRecognizer(DefaultID)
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
	// A clipped one-word "stop" is the hard case: 37 of 40 when measured at length.
	alone := 0
	phrase := 0
	for range 12 {
		n, _ := stops("Stop!")
		alone += min(n, 1)
		n, _ = stops("Okay, stop!")
		phrase += min(n, 1)
	}
	t.Logf("caught %d of 12 alone, %d of 12 as \"okay, stop\"", alone, phrase)
	if phrase < 11 {
		t.Errorf("\"okay, stop\" was caught only %d times in 12", phrase)
	}
	if alone < 9 {
		t.Errorf("a lone stop was caught only %d times in 12", alone)
	}
	for _, s := range []string{"Open the shop page and scroll to the top.", "Can you sell the old laptop on the store?", "Type hello world and press enter."} {
		if n, _ := stops(s); n != 0 {
			t.Errorf("false stop in %q", s)
		}
	}
}

// TestPauseBeforeSpeech guards against losing words that start just as an idle
// recogniser would time out, which used to happen after about 2.4s of silence.
func TestPauseBeforeSpeech(t *testing.T) {
	spk, err := LoadSpeaker()
	if err != nil {
		t.Skip(err)
	}
	rec, err := LoadRecognizer(DefaultID)
	if err != nil {
		t.Skip(err)
	}
	const line = "Scroll down the page."
	for gap := 1600; gap <= 3200; gap += 200 {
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
		if len(finals) != 2 || !strings.Contains(finals[1], "down the page") {
			t.Errorf("%dms pause: heard %q", gap, finals)
		}
	}
}

// TestNoisyMicrophone uses the background level of a real high-gain webcam mic: a pause
// must still end the sentence promptly.
func TestNoisyMicrophone(t *testing.T) {
	spk, err := LoadSpeaker()
	if err != nil {
		t.Skip(err)
	}
	rec, err := LoadRecognizer(DefaultID)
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
	for s, want := range map[string]bool{"go to line": true, "fmt dot print line": false, "undo that": false, "new line": false, "a function called": true, "write a function that": true, "save the file": false, "": false} {
		if unfinished(s) != want {
			t.Errorf("unfinished(%q) = %v", s, !want)
		}
	}
}
