// Package plugins lists the plugins that swoop comes with, and joins those that help each
// other. A new one is added here.
package plugins

import (
	"context"
	"path/filepath"
	"slices"

	"swoop/internal/apps/browser"
	"swoop/internal/apps/code"
	"swoop/internal/command"
	"swoop/internal/dirs"
	"swoop/internal/draw"
	"swoop/internal/handover"
	"swoop/internal/plugin"
	"swoop/internal/servers"
	"swoop/internal/sketch"
)

// All is what swoop comes with and the servers that are added to it, but for the plugins named
// in off. The editor and the browser are the caller's, who also has other uses for them.
func All(editor *code.Code, web *browser.Browser, added []*servers.Server, off string) ([]plugin.Plugin, error) {
	drawing := draw.New(sketch.NewAlbum(filepath.Join(dirs.State(), "swoop", "pictures")))
	drawing.OnPage = func(ctx context.Context) (out []sketch.Shot, _ error) {
		ps, err := web.Pictures(ctx)
		for _, p := range ps {
			out = append(out, sketch.Shot(p))
		}
		return out, err
	}
	all := []plugin.Plugin{drawing, plugin.OfApp(editor), plugin.OfApp(web), command.New(), handover.New()}
	for _, v := range added {
		all = append(all, v)
	}
	on, err := plugin.Without(all, off)
	if !slices.ContainsFunc(on, func(p plugin.Plugin) bool { return p.Name() == web.Name() }) {
		drawing.OnPage = nil
	}
	return on, err
}
