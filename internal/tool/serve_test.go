package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestServe(t *testing.T) {
	tools := []Tool{New("greet", "Say hello.", "\n- greet takes a name.", func(_ context.Context, a struct{ Name string }) (Result, error) {
		if a.Name == "" {
			return Result{}, errors.New("whom?")
		}
		return Result{Text: "Hello " + a.Name, Image: []byte{1, 2}}, nil
	}, Str("name", "whom"))}
	in := `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":1,"method":"tools/list"}
{"jsonrpc":"2.0","id":"x","method":"tools/call","params":{"name":"greet","arguments":{"name":"Ada"}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"greet"}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"none"}}
nonsense
{"jsonrpc":"2.0","id":5,"method":"resources/list"}`
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(in), &out, "test", tools); err != nil {
		t.Fatal(err)
	}
	ls := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{`"protocolVersion":"2025-03-26"`, `"required":["name"]`, `"data":"AQI="`, `"isError":true`, `no tool none`, `-32700`, `-32601`}
	if len(ls) != len(want) {
		t.Fatalf("%d answers:\n%s", len(ls), out.String())
	}
	for i, w := range want {
		if !json.Valid([]byte(ls[i])) || !strings.Contains(ls[i], w) {
			t.Errorf("%s lacks %s", ls[i], w)
		}
	}
	if !strings.Contains(ls[2], `"id":"x"`) || !strings.Contains(ls[2], "Hello Ada") {
		t.Error(ls[2])
	}
}
