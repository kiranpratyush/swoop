package tool

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
)

// Serve offers tools to another program over the Model Context Protocol, one message to a
// line, until in ends. Any agent that speaks it can use them.
func Serve(ctx context.Context, in io.Reader, out io.Writer, name string, tools []Tool) error {
	type object = map[string]any
	send := json.NewEncoder(out)
	send.SetEscapeHTML(false)
	r := bufio.NewReader(in)
	for {
		l, err := r.ReadBytes('\n')
		if len(strings.TrimSpace(string(l))) > 0 {
			var m struct {
				ID     json.RawMessage
				Method string
				Params struct {
					ProtocolVersion, Name string
					Arguments             json.RawMessage
				}
			}
			if json.Unmarshal(l, &m) != nil {
				if err := send.Encode(object{"jsonrpc": "2.0", "id": nil, "error": object{"code": -32700, "message": "not JSON"}}); err != nil {
					return err
				}
				continue
			}
			if m.ID == nil { // a notification asks for no answer
				if err != nil {
					break
				}
				continue
			}
			var result any
			var bad object
			switch m.Method {
			case "initialize":
				v := m.Params.ProtocolVersion
				if v == "" {
					v = "2025-06-18"
				}
				result = object{"protocolVersion": v, "capabilities": object{"tools": object{}}, "serverInfo": object{"name": name, "version": "1"}}
			case "ping":
				result = object{}
			case "tools/list":
				list := []object{}
				for _, t := range tools {
					need := t.Required()
					if need == nil {
						need = []string{}
					}
					list = append(list, object{"name": t.Name(), "description": t.About() + "\n" + strings.TrimPrefix(strings.TrimSpace(t.Hint()), "- "),
						"inputSchema": object{"type": "object", "properties": t.Inputs(), "required": need}})
				}
				result = object{"tools": list}
			case "tools/call":
				t := Find(tools, m.Params.Name)
				if t == nil {
					bad = object{"code": -32602, "message": "no tool " + m.Params.Name}
					break
				}
				args := m.Params.Arguments
				if len(args) == 0 {
					args = json.RawMessage("{}")
				}
				res, err := t.Do(ctx, args)
				if err != nil {
					result = object{"isError": true, "content": []object{{"type": "text", "text": err.Error()}}}
					break
				}
				says := []object{{"type": "text", "text": res.Text}}
				if len(res.Image) > 0 {
					says = append(says, object{"type": "image", "mimeType": "image/jpeg", "data": base64.StdEncoding.EncodeToString(res.Image)})
				}
				result = object{"content": says}
			default:
				bad = object{"code": -32601, "message": "no method " + m.Method}
			}
			answer := object{"jsonrpc": "2.0", "id": m.ID}
			if bad != nil {
				answer["error"] = bad
			} else {
				answer["result"] = result
			}
			if err := send.Encode(answer); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
	return nil
}
