//go:build linux

package brainink

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"swoop/internal/apps"
)

func TestBrainInkDescribeAndDo(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "swoop.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var seenOps []string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				for sc := bufio.NewScanner(conn); sc.Scan(); {
					var req struct {
						Op     string `json:"op"`
						Action string `json:"action"`
					}
					_ = json.Unmarshal(sc.Bytes(), &req)
					seenOps = append(seenOps, req.Op)
					var out any
					switch req.Op {
					case "context":
						out = map[string]any{
							"ok": true, "target": "desktop", "book": "b1",
							"title": "Algorithms", "page": 3, "count": 5,
							"books": []map[string]any{{"id": "b1", "title": "Algorithms", "pages": 5}},
						}
					default:
						out = map[string]any{"ok": true, "target": "desktop", "text": "did " + req.Op}
					}
					b, _ := json.Marshal(out)
					_, _ = conn.Write(append(b, '\n'))
				}
			}(c)
		}
	}()

	bi := New()
	bi.Sock = sock

	desc := bi.Describe(context.Background(), apps.Window{Class: "brain-ink-desk", Title: "Algorithms — Brain Ink"})
	if !strings.Contains(desc, "Algorithms") || !strings.Contains(desc, "page 3 of 5") {
		t.Fatalf("unexpected Describe: %q", desc)
	}
	if got := bi.Words(); len(got) != 1 || got[0] != "Algorithms" {
		t.Fatalf("unexpected Words: %v", got)
	}
	if other := bi.Describe(context.Background(), apps.Window{Class: "firefox", Title: "News"}); other != "" {
		t.Fatalf("should ignore non-Brain Ink window, got %q", other)
	}

	res, err := bi.Do(context.Background(), json.RawMessage(`{"op":"write","commands":"TEXT 100 100 | hi"}`))
	if err != nil || res != "did write" {
		t.Fatalf("Do(write) = %q, %v", res, err)
	}
}
