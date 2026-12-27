package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"strings"
	"testing"

	"swoop/internal/apps"
)

// The pictures a page shows are taken once each, and never from a page with something private.
func TestPictures(t *testing.T) {
	b, srv := open(t)
	ctx := context.Background()
	if _, err := b.Do(ctx, json.RawMessage(`{"op":"new_tab","url":"`+srv+`/pictures"}`)); err != nil {
		t.Fatal(err)
	}
	b.Describe(ctx, apps.Window{Class: "brave-browser", Title: "Pictures - Brave"})
	ps, err := b.Pictures(ctx)
	if err != nil || len(ps) != 1 || ps[0].Title != "A red square" {
		t.Fatalf("%d pictures, %v", len(ps), err)
	}
	if m, _, err := image.Decode(bytes.NewReader(ps[0].Data)); err != nil || m.Bounds().Dx() != 300 {
		t.Error("not the picture:", err)
	}
	b.bare = true
	if _, err := b.Pictures(ctx); err == nil {
		t.Error("took pictures of a private page")
	}

	// Not described yet: the tab is found from the window in front, and never guessed.
	b.bare, b.tab = false, ""
	b.front = apps.Window{Class: "brave-browser", Title: "Pictures - Brave"}
	if ps, err := b.Pictures(ctx); err != nil || len(ps) != 1 {
		t.Errorf("not described: %d pictures, %v", len(ps), err)
	}
	for _, w := range []apps.Window{{Class: "firefox", Title: "Pictures"}, {Class: "brave-browser", Title: "Another - Brave"}} {
		b.tab, b.front = "", w
		if _, err := b.Pictures(ctx); err == nil {
			t.Errorf("took pictures while %q was in front", w.Title)
		}
	}
	if _, err := b.Do(ctx, json.RawMessage(`{"op":"new_tab","url":"`+srv+`/bare"}`)); err != nil {
		t.Fatal(err)
	}
	b.bare, b.tab, b.front = false, "", apps.Window{Class: "brave-browser", Title: "Bare - Brave"}
	if _, err := b.Pictures(ctx); err == nil || !strings.Contains(err.Error(), "private") {
		t.Error("a private page that was not described:", err)
	}
}
