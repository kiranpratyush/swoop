package model

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"swoop/internal/acp"
)

var copilot = program{
	command: "copilot", get: "npm install -g @github/copilot, then copilot login",
	runs: isCopilot, start: startCopilot, room: tooLong,
}

// isCopilot reports whether a model is one that GitHub's Copilot CLI is to run, written as
// copilot, for its own choice, or copilot/model.
func isCopilot(model string) bool {
	return model == "copilot" || strings.HasPrefix(model, "copilot/")
}

// startCopilot gives the CLI none of its own many tools.
func startCopilot(dir, model, effort, prompt string, act *actor) (process, error) {
	args := []string{"--acp", "--available-tools", "swoop-act", "--allow-tool", "swoop", "--disable-builtin-mcps",
		"--no-custom-instructions", "--no-ask-user", "--no-auto-update", "--log-level", "none"}
	if _, name, _ := strings.Cut(model, "/"); name != "" {
		args = append(args, "--model", name)
	}
	if effort != "" {
		args = append(args, "--reasoning-effort", effort)
	}
	cmd := exec.Command("copilot", args...)
	env, keeps := copilotEnv(dir)
	cmd.Env = env
	return startACP(cmd, dir, model, prompt, act, dialect{
		name:    "copilot",
		notices: true,
		tune: func(c *acp.Conn, s acp.Session) error {
			if id, least := leastEffort(s.Options, act != nil); effort == "" && id != "" {
				c.Set(s.ID, id, least) // if it will not, it is only slower
			}
			return nil
		},
		over: func(session string) { forget(keeps, session) },
	})
}

// leastEffort finds the setting for how much a model thinks, and the least that it offers:
// left to itself Copilot takes medium, which costs a second or more at every turn. A model
// that plans should think a little. Which levels there are differs by model, and some have
// none to choose from.
func leastEffort(all []acp.Option, acts bool) (id, value string) {
	levels := []string{"low"}
	if acts {
		levels = []string{"none", "minimal", "low"}
	}
	for _, o := range all {
		if o.Category != "thought_level" {
			continue
		}
		for _, l := range levels {
			for _, v := range o.Options {
				if v.Value == l {
					return o.ID, l
				}
			}
		}
	}
	return "", ""
}

// copilotEnv gives the CLI a home of its own where possible, so that it neither loads the
// user's extensions nor keeps a history with pictures of their screen. It is signed in with
// the GitHub CLI's account then; without that it needs its usual home, where its login is,
// and what it keeps there of our sessions is for us to clear away.
func copilotEnv(dir string) (env []string, keeps string) {
	env = os.Environ()
	token := os.Getenv("COPILOT_GITHUB_TOKEN")
	if token == "" {
		out, _ := exec.Command("gh", "auth", "token").Output()
		token = strings.TrimSpace(string(out))
	}
	if token != "" {
		return append(env, "COPILOT_GITHUB_TOKEN="+token, "COPILOT_HOME="+filepath.Join(dir, "copilot")), ""
	}
	home := os.Getenv("COPILOT_HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return env, ""
		}
		home = filepath.Join(h, ".copilot")
	}
	return env, filepath.Join(home, "session-state")
}

var sessionID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// forget removes the pictures and words of a session that is over: this one and no other.
func forget(keeps, session string) {
	if keeps != "" && sessionID.MatchString(session) {
		os.RemoveAll(filepath.Join(keeps, session))
	}
}
