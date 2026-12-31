package model

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"swoop/internal/acp"
)

var agy = program{
	command: "agy", get: "https://antigravity.google",
	runs: isGemini, start: startAgy, room: tooSeen,
	grid: true, listens: true, usage: []string{"usage"},
}

// tooSeen is tooLong for Gemini. Old pictures slow it down far more: 30 of them take it
// from 3 seconds a turn to 5.
const tooSeen = 25_000

// isGemini reports whether a model is a Gemini model, which Google's agy CLI runs. Its name
// ends in how much it is to think, as in gemini-4-neon-low.
func isGemini(model string) bool { return strings.HasPrefix(model, "gemini-") }

const agyActs = `
- Call ONLY the "swoop" MCP server's "act" tool (ServerName: "swoop", ToolName: "act", Arguments: {"actions": [...]}). Never use built-in file, shell, web, or other tools, and never read MCP schema files from disk: every valid action and parameter is described here.
- When nothing is left to do after these actions, end the same list with finish: it saves the user the wait for another reply.
The exact JSON schema of the swoop act tool:
`

const agyThinks = `

Answer in text only, in the forms given above. Never use a tool: you have none.`

// agyAgent replaces agy's own instructions and tools, which are long and slow it down.
const agyAgent = "---\nname: swoop\ndescription: Operates the desktop.\nmainAgent: true\nsubagent: false\nexcludeDefaultComponents: true\n---\n# Instructions\n"

// startAgy runs the CLI sandboxed. Should it have a tool of its own after all, each use of
// it is refused when it asks.
func startAgy(dir, model, _ /* part of the name */, prompt string, act *actor) (process, error) {
	if act != nil {
		prompt += agyActs + string(act.schema)
	} else {
		prompt += agyThinks
	}
	agents := filepath.Join(dir, ".agents", "agents")
	if err := os.MkdirAll(agents, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(agents, "swoop.md"), []byte(agyAgent+prompt), 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command("agy", "acp", "--sandbox", "--include-default-customizations=false", "--agent", "swoop")
	return startACP(cmd, dir, model, "", act, dialect{
		name:   "agy",
		unseen: true,
		tune: func(c *acp.Conn, s acp.Session) (err error) {
			if s.Models != nil {
				_, err = c.Do("session/set_model", map[string]any{"sessionId": s.ID, "modelId": model})
			} else if slices.ContainsFunc(s.Options, func(o acp.Option) bool { return o.ID == "model" }) {
				err = c.Set(s.ID, "model", model)
			}
			if err != nil {
				return fmt.Errorf("model %q: %w", model, err)
			}
			return nil
		},
		allow: func(call json.RawMessage) bool { return act != nil && isAct(call) },
	})
}

// isAct tells swoop's own tool from all others.
func isAct(call json.RawMessage) bool {
	var c struct {
		Name string
		Args struct{ ServerName, ToolName string }
	}
	return json.Unmarshal(call, &c) == nil && c.Name == "call_mcp_tool" && c.Args.ServerName == "swoop" && c.Args.ToolName == "act"
}
