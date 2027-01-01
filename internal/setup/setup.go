// Package setup fetches what swoop needs once: the speech models and the VS Code bridge.
package setup

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

type model struct{ release, name, sum string }

const source = "https://github.com/k2-fsa/sherpa-onnx/releases/download"

var models = []model{
	{"asr-models", "sherpa-onnx-nemotron-speech-streaming-en-0.6b-560ms-int8-2026-04-25", "78e2b79fcf7271553a74402a76b771b09ea40117a39566a79f52235b23db6358"},
	{"asr-models", "sherpa-onnx-nemo-parakeet-tdt-0.6b-v2-int8", "32138e576b4f074155bb3c51f3a7c242c741948b5fce2c6e670cfbf43ccd4775"},
	{"tts-models", "vits-piper-en_US-ljspeech-medium", "3dfb4b759d8be032a4903a9538d128b0fda2a06ab1de6cbc2d93a97e2dd83dba"},
	{"kws-models", "sherpa-onnx-kws-zipformer-gigaspeech-3.3M-2024-01-01", "f170013b4716e41b62b9bfd809687c207cef798ef9bc6534d524e17af9b6561a"},
}

// Voice downloads the speech models that dir lacks, all at once, about 1 GB.
func Voice(dir string, out io.Writer) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	done := make(chan error, len(models))
	var p progress
	defer p.show(out)()
	for _, m := range models {
		if _, err := os.Stat(filepath.Join(dir, m.name, "tokens.txt")); err == nil {
			fmt.Fprintln(out, "  already there:", m.name)
			done <- nil
			continue
		}
		fmt.Fprintln(out, "  downloading:", m.name)
		go func() {
			err := fetch(source+"/"+m.release+"/"+m.name+".tar.bz2", m, dir, &p)
			if err != nil {
				err = fmt.Errorf("%s: %w", m.name, err)
			}
			done <- err
		}()
	}
	var err error
	for range models {
		err = errors.Join(err, <-done)
	}
	return err
}

// fetch unpacks into a directory of its own and moves the model into place only when its
// checksum is right.
func fetch(url string, m model, dir string, p *progress) error {
	res, err := http.Get(url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	tmp, err := os.MkdirTemp(dir, ".get-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	sum := sha256.New()
	p.all.Add(res.ContentLength)
	body := io.TeeReader(io.TeeReader(res.Body, p), sum)
	if err := unpack(bzip2.NewReader(body), tmp); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, body); err != nil {
		return err
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != m.sum {
		return fmt.Errorf("the download is not what was expected (sha256 %s)", got)
	}
	return os.Rename(filepath.Join(tmp, m.name), filepath.Join(dir, m.name))
}

// progress counts what has arrived of all downloads together.
type progress struct{ got, all atomic.Int64 }

func (p *progress) Write(b []byte) (int, error) { p.got.Add(int64(len(b))); return len(b), nil }

// show keeps a line up to date until the function it returns is called.
func (p *progress) show(out io.Writer) func() {
	stop, done := make(chan bool), make(chan bool)
	line := func() {
		if all := p.all.Load(); all > 0 {
			fmt.Fprintf(out, "\r  %d of %d MB, %d%%   ", p.got.Load()>>20, all>>20, 100*p.got.Load()/all)
		}
	}
	go func() {
		defer close(done)
		for t := time.NewTicker(time.Second); ; {
			select {
			case <-t.C:
				line()
			case <-stop:
				t.Stop()
				if line(); p.all.Load() > 0 {
					fmt.Fprintln(out)
				}
				return
			}
		}
	}()
	return func() { close(stop); <-done }
}

func unpack(r io.Reader, dir string) error {
	root, err := os.OpenRoot(dir) // nothing gets out of it, whatever the archive says
	if err != nil {
		return err
	}
	defer root.Close()
	for t := tar.NewReader(r); ; {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		name := filepath.FromSlash(path.Clean(h.Name))
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeReg:
			if err = root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				return err
			}
			var f *os.File
			if f, err = root.Create(name); err != nil {
				return err
			}
			_, err = io.Copy(f, t)
			err = errors.Join(err, f.Close())
		}
		if err != nil {
			return err
		}
	}
}

// Code packs the bridge extension and installs it into VS Code. Undo it with
// code --uninstall-extension local.swoop-bridge.
func Code(files fs.FS, out io.Writer, args ...string) error {
	code, err := exec.LookPath("code")
	if err != nil {
		return errors.New("the code command was not found: install VS Code, with its command on the PATH")
	}
	dir, err := os.MkdirTemp("", "swoop-bridge")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	to := filepath.Join(dir, "swoop-bridge.vsix")
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	if err := errors.Join(pack(files, f), f.Close()); err != nil {
		return err
	}
	c := exec.Command(code, append(args, "--install-extension", to, "--force")...)
	c.Env = append(os.Environ(), "NODE_NO_WARNINGS=1")
	c.Stdout, c.Stderr = out, out
	return c.Run()
}

func pack(files fs.FS, to io.Writer) error {
	b, err := fs.ReadFile(files, "package.json")
	if err != nil {
		return err
	}
	var p struct {
		Name, Version, Publisher, DisplayName, Description string
		Engines                                            struct{ VSCode string }
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	manifest := strings.NewReplacer("NAME", p.Name, "VERSION", p.Version, "PUBLISHER", p.Publisher, "TITLE", p.DisplayName, "ABOUT", p.Description, "ENGINE", p.Engines.VSCode).Replace(`<?xml version="1.0" encoding="utf-8"?>
<PackageManifest Version="2.0.0" xmlns="http://schemas.microsoft.com/developer/vsx-schema/2011">
<Metadata><Identity Language="en-US" Id="NAME" Version="VERSION" Publisher="PUBLISHER"/>
<DisplayName>TITLE</DisplayName><Description>ABOUT</Description>
<Properties><Property Id="Microsoft.VisualStudio.Code.Engine" Value="ENGINE"/></Properties></Metadata>
<Installation><InstallationTarget Id="Microsoft.VisualStudio.Code"/></Installation><Dependencies/>
<Assets><Asset Type="Microsoft.VisualStudio.Code.Manifest" Path="extension/package.json" Addressable="true"/></Assets></PackageManifest>`)
	z := zip.NewWriter(to)
	add := func(name string, b []byte) {
		if w, e := z.Create(name); e != nil {
			err = errors.Join(err, e)
		} else if _, e := w.Write(b); e != nil {
			err = errors.Join(err, e)
		}
	}
	add("extension.vsixmanifest", []byte(manifest))
	add("[Content_Types].xml", []byte(`<?xml version="1.0" encoding="utf-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension=".json" ContentType="application/json"/><Default Extension=".js" ContentType="application/javascript"/>
<Default Extension=".vsixmanifest" ContentType="text/xml"/></Types>`))
	for _, name := range []string{"package.json", "extension.js", "dictate.js", "brainink.js"} {
		b, e := fs.ReadFile(files, name)
		err = errors.Join(err, e)
		add("extension/"+name, b)
	}
	return errors.Join(err, z.Close())
}
