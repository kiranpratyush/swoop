package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"swoop/internal/dirs"
	"swoop/internal/platform/host"
	"swoop/internal/studio"
	"swoop/internal/tool"
)

// workshop is the studio on its own, for other programs: no model, no screen, no voice.
func workshop(folder string) *studio.Studio {
	state := filepath.Join(dirs.State(), "swoop")
	return &studio.Studio{Finder: studio.NewFinder(filepath.Join(state, "pictures")), State: filepath.Join(state, "made"), Folder: folder, Around: dirs.Around(),
		Show: func(_ context.Context, file string) error { return host.Show(file) }}
}

// makeFile is "swoop make": Markdown comes in, a file goes out.
func makeFile(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("swoop make", flag.ContinueOnError)
	look := fs.String("look", "", "design, colour, size: \"editorial #8c2f39\"")
	design := fs.String("template", "", "a .pptx or .potx to take the design from")
	page := fs.Int("page", 0, "change only this page of a file made before")
	open := fs.Bool("open", false, "open the result")
	glance := fs.String("preview", "", "also save all pages at a glance, as this .jpg")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: swoop make [flags] FILE < text.md     FILE ends in .pptx, .png, .jpg or .svg")
		fs.PrintDefaults()
		fmt.Fprintln(fs.Output(), studio.Hint)
	}
	name := ""
	for len(args) > 0 { // flags may stand before the name or after it
		if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
			return nil
		} else if err != nil {
			return err
		}
		if args = fs.Args(); len(args) > 0 {
			if name != "" {
				return fmt.Errorf("one file at a time: %s or %s?", name, args[0])
			}
			name, args = args[0], args[1:]
		}
	}
	if name == "" {
		fs.SetOutput(out)
		fs.Usage()
		return nil
	}
	here, err := os.Getwd()
	if err != nil {
		return err
	}
	text := []byte{}
	if f, ok := in.(*os.File); !ok || !terminal(f) {
		if text, err = io.ReadAll(in); err != nil {
			return err
		}
	}
	if *design != "" {
		if *design, err = filepath.Abs(*design); err != nil {
			return err
		}
	}
	s := workshop(here)
	ask, _ := json.Marshal(map[string]any{"file": name, "text": string(text), "look": *look, "template": *design, "page": *page, "open": *open})
	r, err := tool.Find(s.Tools(), "make").Do(context.Background(), ask)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, r.Text)
	if *glance != "" && len(r.Image) > 0 {
		return os.WriteFile(*glance, r.Image, 0o644)
	}
	return nil
}
