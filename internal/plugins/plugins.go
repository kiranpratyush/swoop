// Package plugins lists the plugins that swoop comes with, and joins those that help each
// other. A new one is added here.
package plugins

import (
	"context"
	"path/filepath"
	"slices"

	"swoop/internal/apps/brainink"
	"swoop/internal/apps/browser"
	"swoop/internal/apps/code"
	"swoop/internal/command"
	"swoop/internal/dirs"
	"swoop/internal/draw"
	"swoop/internal/plugin"
	"swoop/internal/studio"
	"swoop/internal/tool"
)

// Builtin is what swoop comes with, but for the plugins named in off. The editor and the
// browser are the caller's, who also has other uses for them.
func Builtin(editor *code.Code, web *browser.Browser, off string) ([]plugin.Plugin, error) {
	state := filepath.Join(dirs.State(), "swoop")
	s := &studio.Studio{Finder: studio.NewFinder(filepath.Join(state, "pictures")), State: filepath.Join(state, "made"), Folder: dirs.Documents(), Around: dirs.Around(), Later: true}
	drawing := draw.New(s.Finder)
	drawing.OnPage = func(ctx context.Context) (out []studio.Shot, _ error) {
		ps, err := web.Pictures(ctx)
		for _, p := range ps {
			out = append(out, studio.Shot(p))
		}
		return out, err
	}
	on, err := plugin.Without([]plugin.Plugin{making{s}, drawing, plugin.OfApp(editor), plugin.OfApp(web), plugin.OfApp(brainink.New()), command.New()}, off)
	if !slices.ContainsFunc(on, func(p plugin.Plugin) bool { return p.Name() == web.Name() }) {
		drawing.OnPage = nil
	}
	return on, err
}

// making is the studio as a plugin: presentations, diagrams, charts and pictures.
type making struct{ s *studio.Studio }

func (making) Name() string                 { return "studio" }
func (m making) Finish(ctx context.Context) { m.s.Finish(ctx) }

func (m making) Tools(h plugin.Host) []tool.Tool {
	m.s.Show = h.Show
	ts := m.s.Tools()
	for i, t := range ts {
		ts[i] = tool.With(t, tool.Traits{Changes: t.Name() == "make"})
	}
	return ts
}
