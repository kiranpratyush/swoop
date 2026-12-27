package model

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
)

// isGemini reports whether a model is a Gemini model, which Google's agy CLI runs. Its name
// ends in how much it is to think, as in gemini-4-neon-low.
func isGemini(model string) bool { return strings.HasPrefix(model, "gemini-") }

const agyActs = `
- Call ONLY the "swoop" MCP server's "act" tool (ServerName: "swoop", ToolName: "act", Arguments: {"actions": [...]}). Never use built-in file, shell, web, or other tools, and never read MCP schema files from disk: every valid action and parameter is described here.
The exact JSON schema of the swoop act tool:
`

const agyThinks = `

Answer in text only, in the forms given above. Never use a tool: you have none.`

// startAgy runs the CLI sandboxed. Its own tools cannot be taken away, so each use of one
// is refused when it asks.
func startAgy(dir, model, _ /* part of the name */, prompt string, act *actor) (process, error) {
	if act != nil {
		prompt += agyActs + string(act.schema)
	} else {
		prompt += agyThinks
	}
	cmd := exec.Command("agy", "acp", "--sandbox", "--include-default-customizations=false")
	return startACP(cmd, dir, model, prompt, act, dialect{
		name: "agy",
		tune: func(s acpSession) *acpCall {
			if s.Models != nil {
				return &acpCall{"session/set_model", map[string]any{"sessionId": s.SessionID, "modelId": model}, true}
			}
			if slices.ContainsFunc(s.ConfigOptions, func(o acpOption) bool { return o.ID == "model" }) {
				return s.option("model", model, true)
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
