package browser

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Picture is one that a page shows. Data holds the bytes already cached by the browser when
// available; URL is set as an https fallback when a cross-origin image lives outside the main
// frame's resource cache.
type Picture struct {
	Data             []byte
	Title, From, URL string
}

const onShow = `[...document.images].map(i => {
  const r = i.getBoundingClientRect(), v = i.checkVisibility?.({opacityProperty: true, visibilityProperty: true}) ?? true;
  const near = i.closest("a,figure,[role=listitem],li,div");
  const nw = i.naturalWidth, nh = i.naturalHeight, ratio = Math.max(r.width / Math.max(1, r.height), r.height / Math.max(1, r.width));
  const a = r.width * r.height * (i.complete ? 1 : 0.1) * (Math.min(nw, nh) >= 400 ? 4 : 1);
  return {u: i.currentSrc || i.src, t: (i.alt || i.title || near?.innerText || "").replace(/\s+/g, " ").trim().slice(0, 90), a,
    ok: v && r.width >= 80 && r.height >= 60 && nw >= 100 && nh >= 60 && ratio < 4.5 && r.bottom > -2 * innerHeight && r.top < 3 * innerHeight};
}).filter(i => i.ok && i.u).sort((a, b) => b.a - a.a).slice(0, 40)`

// Pictures gives those of the page that was described last, the largest first.
func (b *Browser) Pictures(ctx context.Context) ([]Picture, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return nil, errors.New("not connected to a browser, so its pictures cannot be taken")
	}
	if b.bare {
		return nil, errors.New("the page shows something private")
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	fresh := b.tab == ""
	if fresh { // not connected when it was described, or the desktop cannot say what has the focus
		if b.front.Class != "" && !isBrowser.MatchString(b.front.Class) {
			return nil, errors.New("no web page is in front")
		}
		if err := b.find(ctx, b.front.Title); err != nil {
			return nil, fmt.Errorf("no web page is in front: %w", err)
		}
	}
	s, err := b.session(ctx, b.tab)
	if err != nil {
		return nil, err
	}
	if fresh { // nobody has looked yet whether it shows something private
		var o struct{ Bare bool }
		if err := b.page(ctx, s, "swoop.outline(9000)", &o); err != nil {
			b.tab = ""
			return nil, err
		}
		if b.bare = o.Bare; b.bare {
			return nil, errors.New("the page shows something private")
		}
	}
	var on []struct{ U, T string }
	if err := b.page(ctx, s, onShow, &on); err != nil {
		return nil, err
	}
	var tree struct {
		FrameTree struct{ Frame struct{ ID, URL string } }
	}
	if err := b.c.call(ctx, s, "Page.getFrameTree", nil, &tree); err != nil {
		return nil, err
	}
	var out []Picture
	seen := map[string]bool{}
	for _, i := range on {
		if seen[i.U] {
			continue
		}
		seen[i.U] = true
		p := Picture{Title: i.T, From: clean(tree.FrameTree.Frame.URL)}
		if rest, ok := strings.CutPrefix(i.U, "data:"); ok {
			head, data, _ := strings.Cut(rest, ",")
			if !strings.HasSuffix(head, ";base64") {
				continue
			}
			p.Data, err = base64.StdEncoding.DecodeString(data)
		} else {
			var r struct {
				Content       string
				Base64Encoded bool
			}
			if err = b.c.call(ctx, s, "Page.getResourceContent", map[string]any{"frameId": tree.FrameTree.Frame.ID, "url": i.U}, &r); err == nil && r.Base64Encoded {
				p.Data, err = base64.StdEncoding.DecodeString(r.Content)
			} else if strings.HasPrefix(i.U, "https://") {
				// Cross-origin full-res previews (e.g. Google Images) may live outside the top frame cache.
				p.URL, err = i.U, nil
			}
		}
		if err == nil && (len(p.Data) > 0 || p.URL != "") {
			out = append(out, p)
		}
	}
	return out, ctx.Err()
}
