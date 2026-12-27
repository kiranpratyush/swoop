package voice

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"swoop/internal/dirs"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

// hintScore is how strongly the expected names are favoured. At 1.5, noise turned into
// "Spotify" and "delete this function" into "default dysfunction"; see TestHints.
const hintScore = 0.8

const RefineID = "sherpa-onnx-nemo-parakeet-tdt-0.6b-v2-int8"

// Refiner hears a finished sentence again, whole. Unlike the streaming model it has the
// full context, and it can be told which names to expect, such as those in the open file.
type Refiner struct {
	dir string

	mu    sync.Mutex // held while decoding or swapping
	r     *sherpa.OfflineRecognizer
	words []string

	wmu     sync.Mutex
	want    []string
	loading bool
	last    time.Time
}

// LoadSecond returns nil without error if the model is not installed: it is optional.
func LoadSecond() (Second, error) {
	f, err := loadRefiner()
	if f == nil { // not an interface that holds nil
		return nil, err
	}
	return f, err
}

func loadRefiner() (*Refiner, error) {
	f := &Refiner{dir: filepath.Join(ModelDir(), RefineID)}
	if _, err := os.Stat(filepath.Join(f.dir, "tokens.txt")); err != nil {
		return nil, nil
	}
	f.words = phrasesFor(nil)
	var err error
	f.r, err = f.load(f.words)
	return f, err
}

func (f *Refiner) load(words []string) (*sherpa.OfflineRecognizer, error) {
	c := sherpa.OfflineRecognizerConfig{
		FeatConfig: sherpa.FeatureConfig{SampleRate: rate, FeatureDim: 80},
		ModelConfig: sherpa.OfflineModelConfig{
			Transducer: sherpa.OfflineTransducerModelConfig{
				Encoder: filepath.Join(f.dir, "encoder.int8.onnx"),
				Decoder: filepath.Join(f.dir, "decoder.int8.onnx"),
				Joiner:  filepath.Join(f.dir, "joiner.int8.onnx"),
			},
			Tokens: filepath.Join(f.dir, "tokens.txt"), ModelType: "nemo_transducer", NumThreads: 4, Provider: "cpu",
			ModelingUnit: "bpe", BpeVocab: filepath.Join(f.dir, "bpe.vocab"),
		},
		DecodingMethod: "modified_beam_search", MaxActivePaths: 4, HotwordsScore: hintScore,
	}
	h, err := os.CreateTemp(dirs.Private(), "swoop-words-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(h.Name())
	fmt.Fprintln(h, strings.Join(words, "\n"))
	h.Close()
	c.HotwordsFile = h.Name()
	r := sherpa.NewOfflineRecognizer(&c)
	if r == nil {
		return nil, fmt.Errorf("could not load the second speech model")
	}
	return r, nil
}

// Hear transcribes one utterance.
func (f *Refiner) Hear(samples []float32, stale func() bool) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if stale() {
		return ""
	}
	s := sherpa.NewOfflineStream(f.r)
	defer sherpa.DeleteOfflineStream(s)
	s.AcceptWaveform(rate, samples)
	f.r.Decode(s)
	return strings.TrimSpace(s.GetResult().Text)
}

// Expect tells it which names are around. They are built into the recogniser, so a real
// change means loading another; that happens in the background and not too often.
func (f *Refiner) Expect(names []string) {
	want := phrasesFor(names)
	f.wmu.Lock()
	defer f.wmu.Unlock()
	f.want = want
	if f.loading {
		return
	}
	f.loading = true
	go func() {
		for {
			f.wmu.Lock()
			want := f.want
			f.mu.Lock()
			same := mostlyIn(want, f.words)
			f.mu.Unlock()
			if same {
				f.loading = false
				f.wmu.Unlock()
				return
			}
			pause := time.Until(f.last.Add(15 * time.Second))
			f.wmu.Unlock()
			if pause > 0 {
				time.Sleep(pause)
				continue
			}
			r, err := f.load(want)
			f.wmu.Lock()
			f.last = time.Now()
			f.wmu.Unlock()
			f.mu.Lock()
			f.words = want // even on failure: trying again would fail again
			if err == nil {
				sherpa.DeleteOfflineRecognizer(f.r)
				f.r = r
			}
			f.mu.Unlock()
		}
	}()
}

func mostlyIn(want, have []string) bool {
	missing := 0
	for _, w := range want {
		if !slices.Contains(have, w) {
			missing++
		}
	}
	return missing <= len(want)/10
}

// base is what programmers say that ordinary speech models mishear.
var base = strings.Split("fmt,fmt dot println,fmt dot printf,sprintf,errorf,if err not nil,open paren,close paren,colon equals,new line,cursor,snake case,camel case,public static void main,string args,for int i,i plus plus,private,protected,async function,await,const,boolean,nil,null,args,struct,enum,"+
	"interface,extends,implements,try catch,import,return,else if,elif,def init,self dot,dot java,dot py,dot go,dot ts,dot js,dot json,go to line,delete lines,"+
	"rename,define a class,constructor,array list,hash map,println,parse,config,boilerplate,refactor,breakpoint,debug,git commit,git status,npm,localhost,workspace,Omarchy,Hyprland,Brave,Spotify,VS Code", ",")

var humps = regexp.MustCompile(`[A-Z]+(?:[a-z0-9]+)?|[a-z0-9]+`)

// phrasesFor turns names into the words people say for them: getUserById, "get user by id".
func phrasesFor(names []string) []string {
	out := slices.Clone(base)
	seen := map[string]bool{}
	for _, b := range base {
		seen[b] = true
	}
	for _, n := range names {
		p := n
		if parts := humps.FindAllString(n, -1); len(parts) > 1 {
			p = strings.ToLower(strings.Join(parts, " "))
		}
		if len(p) < 4 || seen[p] || strings.ContainsFunc(p, func(r rune) bool { return r > 127 }) {
			continue
		}
		seen[p] = true
		if out = append(out, p); len(out) >= len(base)+120 {
			break
		}
	}
	return out
}

// unfinished reports whether a sentence stops where nobody stops: after "called", "to",
// "for int". Someone dictating code pauses there to think.
func unfinished(s string) bool {
	ws := words(s)
	if len(ws) == 0 {
		return false
	}
	last, before := ws[len(ws)-1], ""
	if len(ws) > 1 {
		before = ws[len(ws)-2]
	}
	switch last {
	case "line", "lines": // "go to line", but not "print line" or "new line"
		return beforeLine[before]
	case "you": // "okay, can you", but not "thank you"
		return asking[before]
	case "that": // "write a function that", but not "undo that"
		return len(ws) > 3
	}
	return dangling[last]
}

var asking = map[string]bool{"can": true, "could": true, "would": true, "will": true, "want": true, "should": true, "if": true, "that": true, "do": true}

var beforeLine = map[string]bool{"to": true, "at": true, "from": true, "select": true, "delete": true, "remove": true, "copy": true, "comment": true, "and": true}

var dangling = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields("the a an to and or with called named of in for if is equals equal dot public private protected static void return returns then from by at line lines " +
		"class function method int string new import into that plus less greater than not while let const var def takes taking which where as on also my your our its their another other " +
		"can could would should i i'm i'll we but because so some any every until till about inside between using without") {
		m[w] = true
	}
	return m
}()
