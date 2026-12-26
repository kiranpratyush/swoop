# swoop

A low-latency, voice-first computer-use agent for Hyprland, inspired by OpenAI's Skydive. Talk, and it clicks, types, codes and fills in forms. Talk again to redirect it, or say "stop". It runs on your signed-in Claude Code CLI, so no API key is needed.

    ./setup-voice.sh        # once: on-device speech models, about 1.3 GB
    ./setup-vscode.sh       # once: the VS Code bridge, for coding by voice
    go build -o swoop .
    ./swoop                 # listen, act, answer in a panel at the side; typing works too
    ./swoop --dry-run       # the same, but only prints the actions
    ./swoop -brain=off      # the fast model alone, without Opus planning alongside
    ./swoop stop            # bind to a key: halt
    ./swoop mute            # bind to a key: microphone on/off
    ./swoop mics            # microphones and their levels; add a name to choose one

For web pages, switch on remote debugging once at `brave://inspect/#remote-debugging` (or `chrome://`), and click Allow when the browser asks. While it is on, other programs on your computer can ask for the same access. Without it, swoop falls back to looking at the screen.

`-via api` uses the Claude API directly instead of the CLI (`ANTHROPIC_API_KEY` or `ant auth login`).

## How it works

    microphone -> stop-word spotter --------------------------> halt
               -> streaming recogniser -> second recogniser --> fixed phrase? done in milliseconds
                                                              \-> hands (Haiku) act at once
                                                              \-> planner (Opus) thinks alongside
    side panel <- reply                 what changed, as text or a screenshot <- actions

- **Two models, no waiting.** Haiku starts on every request immediately. Unmistakably direct commands ("open Spotify", "go to line 40") never reach Opus, which is most of the cost. Anything else goes to Opus at the same moment: if it is simple after all, Opus steps aside in about a second; otherwise its plan rides along with Haiku's next look, and it checks the result before you get an answer. Haiku can also ask Opus for advice mid-task, and Opus is called in when Haiku gets nowhere.
- **Apps over pixels.** VS Code and the browser describe themselves in text and take exact commands, so no screenshot is sent. Windows, workspaces and monitors go through Hyprland's socket, and system settings through an allowlisted part of the `omarchy` command. Everything else is mouse, keyboard and screenshots.
- **Speech stays local.** A streaming model shows words as you speak. A second one hears each sentence again, primed with the names in the open file or page. Where they disagree, Claude gets both versions.
- **Fixed phrases skip the model**: "go to line forty two", "delete lines ten to fifteen", "undo", "save", "run it", "workspace three", "move this window to the other screen". See `internal/grammar`.

## Coding by voice

With VS Code focused you can dictate code ("public static void main"), navigate ("go to the greet method"), edit ("make max retries five"), create, find, search and rename, use the clipboard and suggestions, debug, and run commands in the terminal. Commands that can destroy or publish something are only typed in; say "run it" to run them.

## Layout

| Package | Role |
| --- | --- |
| `internal/loop` | how models, desktop and user take turns; knows no specific model, app or system |
| `internal/agent` | the models (`Hands`, `Mind`) and the desktop (`World`) behind it |
| `internal/apps` | programs driven through their own interface: `code`, `browser` |
| `internal/ui` | the panel and pointer; a new system needs one new `Screen` |
| `internal/voice`, `internal/grammar` | hearing, and commands that need no model |
| `internal/wl`, `screen`, `input`, `hypr` | Wayland and Hyprland, in pure Go |
| `vscode` | the bridge extension |

`swoop bench` measures the local part; `-trace FILE` logs every turn.

## Safety and privacy

It drives your real desktop. "Stop", moving the mouse, Ctrl+C or `swoop stop` halts it and releases held buttons.

Enforced in code:
- Passwords, card numbers, codes and the like in web forms are never read out of the page or filled in, also after "show password", and no screenshot is taken while one is readable. This needs the browser connection above, and goes by each field's type and name, so an oddly named field can slip through.
- In VS Code, the contents of `.env`, key and credential files are withheld, but a terminal command you ask for can still print them.
- The `omarchy` tool cannot install, remove, reset or reveal passwords. Shutting down, rebooting and logging out need those words from you.
- File edits stay inside the open folder.

Only instructions to the model, not limits: asking before sending, buying or deleting. Actions run before a reply is complete, so one that is cut off may already have acted.

What leaves the machine: your words as text, and what is on show, to Claude. What stays: audio, and a list of your requests and replies in `~/.local/state/swoop/history.jsonl`, of which the planner is shown the last 30 (`-history=false` turns this off).

## Limits

- English only. The microphone is open while swoop runs, so use `swoop mute` around other conversations.
- A lone "stop" is caught about 9 times in 10, "okay, stop" 12 in 12. For certainty, move the mouse.
- Outside VS Code and the browser it is vision only, and turn-based, so it cannot follow moving targets.
- Rotated and 10-bit outputs are unsupported. Text outside the US layout needs `wtype`.

## Tests

`go test ./...` runs the real binary against a scripted model server in headless sway, VS Code and Brave in throwaway profiles, so it never touches your session. `SWOOP_LIVE=1` adds tests against your real Claude CLI, which use a little of your plan.
