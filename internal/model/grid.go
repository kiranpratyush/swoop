package model

import (
	"encoding/json"

	"swoop/internal/tool"
)

// Gemini sees places on a grid of 0 to 1000 in both directions, whatever the size of the
// picture. Made to give pixels, it either converts them, which takes it seconds of thought,
// or does not, and misses. So it may use its grid, and the places are converted here.
const gridSize = 1000

const gridHint = `
- Every place you give (coordinate, start_coordinate, region, part, swatches, hex, dialog, ok) is on a grid that goes from 0 to 1000 across the latest full screenshot and from 0 to 1000 down it, x before y, whatever is said about pixels elsewhere. Give what you see at once; never convert it. Places in the list of windows are in pixels: do not copy them.`

var places = []string{"coordinate", "start_coordinate", "region", "part", "swatches", "hex", "dialog", "ok"}

// offGrid gives an action with its places in pixels.
func offGrid(env tool.Env, action json.RawMessage) json.RawMessage {
	d, ok := env.(interface{ Size() (w, h int) })
	if !ok {
		return action
	}
	w, h := d.Size()
	var in map[string]json.RawMessage
	if json.Unmarshal(action, &in) != nil {
		return action
	}
	changed := false
	for _, name := range places {
		var at []float64
		if json.Unmarshal(in[name], &at) != nil || len(at) == 0 {
			continue
		}
		px := make([]int, len(at))
		for i, v := range at {
			size := w
			if i%2 == 1 {
				size = h
			}
			px[i] = int(v * float64(size) / gridSize)
			if v == gridSize && len(at) == 2 { // the very edge is still on the screen
				px[i] = size - 1
			}
		}
		in[name], _ = json.Marshal(px)
		changed = true
	}
	if !changed {
		return action
	}
	out, err := json.Marshal(in)
	if err != nil {
		return action
	}
	return out
}
