//go:build linux

package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A page that comes from afar is waited for, though the old one stays on show meanwhile,
// and a click that asks for nothing is not.
func TestWaitsForThePage(t *testing.T) {
	const far = 900 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/far" {
			time.Sleep(far)
			fmt.Fprint(rw, `<title>Far</title><body style="background:#036;color:white"><h1>Here at last</h1>`)
			return
		}
		fmt.Fprint(rw, `<title>Near</title><style>body{margin:0}a,p{position:absolute;top:200px;height:200px;width:400px;font-size:60px}</style><p style="left:0">text</p><a style="left:600px" href="/far">link</a>`)
	}))
	defer srv.Close()
	w := setupApp(t, "",
		reply{calls: []call{{name: "left_click", input: `{"coordinate":[60,250]}`}}},
		reply{calls: []call{{name: "left_click", input: `{"coordinate":[440,250]}`}}},
		reply{text: "Open."})
	w.browse(srv.URL, "1")
	w.until("the page", func() bool { return len(w.tabs()) == 1 && w.tabs()[0] == "Near" })
	time.Sleep(time.Second)
	w.env = append(w.env, "SWOOP_BROWSER="+filepath.Dir(w.log)+"/none")
	_, turns := w.swoop("-via", "api", "open the link")
	if len(turns) < 2 {
		t.Fatalf("%d turns", len(turns))
	}
	if s := turns[0]["settle_ms"]; s < 200 || s > 700 {
		t.Errorf("a click on nothing took %.0f ms", s)
	}
	if s := turns[1]["settle_ms"]; s < float64(far.Milliseconds()) || s > 2200 {
		t.Errorf("waited %.0f ms for a page that takes %v", s, far)
	}
	if n := strings.Join(w.tabs(), ","); n != "Far" {
		t.Errorf("tabs %s", n)
	}
}

// Who has seen the screen and then waits is not told after a moment that nothing came.
func TestWaitLasts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		fmt.Fprint(rw, `<title>Slow</title><body style="margin:0"><button style="position:absolute;top:200px;left:600px;width:400px;height:200px" onclick="setTimeout(()=>document.body.style.background='#036',2300)">go</button>`)
	}))
	defer srv.Close()
	w := setupApp(t, "",
		reply{calls: []call{{name: "left_click", input: `{"coordinate":[440,250]}`}}},
		reply{calls: []call{{name: "wait", input: `{"duration":4}`}}},
		reply{calls: []call{{name: "wait", input: `{"duration":1}`}}},
		reply{text: "Blue."})
	w.browse(srv.URL, "1")
	w.until("the page", func() bool { return len(w.tabs()) == 1 && w.tabs()[0] == "Slow" })
	time.Sleep(time.Second)
	w.env = append(w.env, "SWOOP_BROWSER="+filepath.Dir(w.log)+"/none")
	_, turns := w.swoop("-via", "api", "press go")
	if len(turns) < 3 {
		t.Fatalf("%d turns", len(turns))
	}
	if s := turns[1]["tail_ms"]; s < 1200 || s > 2900 {
		t.Errorf("waited %.0f ms, want until the change", s)
	}
	if s := turns[2]["tail_ms"]; s < 900 || s > 1400 {
		t.Errorf("waited %.0f ms for nothing, want the second it asked for", s)
	}
}
