package model

import (
	"encoding/json"
	"testing"

	"swoop/internal/sim"
)

type sized struct{ *sim.Office }

func (sized) Size() (int, int) { return 1280, 720 }

func TestOffGrid(t *testing.T) {
	for in, want := range map[string]string{
		`{"action":"left_click","coordinate":[208,490]}`:                 `{"action":"left_click","coordinate":[266,352]}`,
		`{"action":"left_click","coordinate":[1000,1000]}`:               `{"action":"left_click","coordinate":[1279,719]}`,
		`{"action":"draw","crop":[10,20,30,40],"region":[0,0,500,1000]}`: `{"action":"draw","crop":[10,20,30,40],"region":[0,0,640,720]}`,
		`{"action":"type","text":"[208, 490]"}`:                          `{"action":"type","text":"[208, 490]"}`,
		`{"action":"left_click"}`:                                        `{"action":"left_click"}`,
	} {
		if got := string(offGrid(sized{sim.New()}, json.RawMessage(in))); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
	const as = `{"action":"left_click","coordinate":[208,490]}`
	if got := string(offGrid(sim.New(), json.RawMessage(as))); got != as {
		t.Errorf("changed %s without a screen", got)
	}
}
