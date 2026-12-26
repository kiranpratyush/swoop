package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"swoop/internal/apps"
)

func TestKeep(t *testing.T) {
	b, _ := open(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<title>Stellen</title><ul><li><a href=/x>Start</a><li><a href=/y>Profil</a></ul><ol>")
		for i := 1; i <= 12; i++ {
			fmt.Fprintf(w, `<li class="card c%d"><a href="/job/%d?s=1">Stelle %d</a><p>Firma %d</p><button>Merken</button></li>`, i, i, i, i)
		}
		fmt.Fprint(w, "</ol><button onclick=\"document.querySelector('ol').insertAdjacentHTML('beforeend','<li class=card><a href=/job/13>Stelle 13</a></li>')\">Weitere</button>")
	}))
	defer srv.Close()
	ctx := context.Background()
	see := func() string { return b.Describe(ctx, apps.Window{Class: "brave-browser", Title: "Stellen - Brave"}) }
	do := func(in map[string]any) string {
		t.Helper()
		raw, _ := json.Marshal(in)
		s, err := b.Do(ctx, raw)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	ref := func(name string) int {
		t.Helper()
		m := regexp.MustCompile(`\[(\d+)\] \w+ "` + name + `"`).FindStringSubmatch(see())
		if m == nil {
			t.Fatalf("no %q in %s", name, see())
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}
	b.tab = ""
	do(map[string]any{"op": "new_tab", "url": srv.URL})
	one := ref("Stelle 3")
	if s := do(map[string]any{"op": "keep", "ref": one, "to": "one"}); !strings.HasPrefix(s, "1 new, 1 kept") {
		t.Error(s)
	}
	if s := do(map[string]any{"op": "keep", "ref": one}); !strings.HasPrefix(s, "11 new, 12 kept") {
		t.Error(s)
	}
	do(map[string]any{"op": "scroll", "to": "bottom"})
	do(map[string]any{"op": "click", "ref": ref("Weitere")})
	if s := do(map[string]any{"op": "keep", "ref": one}); !strings.HasPrefix(s, "1 new, 13 kept") {
		t.Error(s)
	}
	l := strings.Split(b.Kept(), "\n")
	if want := "1. [Stelle 3](" + srv.URL + "/job/3?s=1) · Firma 3"; len(l) != 13 || !strings.HasPrefix(l[0], want) || strings.Contains(b.Kept(), "Profil") {
		t.Errorf("%d kept, first %q", len(l), l[0])
	}
	do(map[string]any{"op": "forget"})
	if b.Kept() != "" {
		t.Error("not forgotten")
	}
}
