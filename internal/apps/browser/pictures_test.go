package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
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
}
