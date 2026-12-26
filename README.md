# swoop

A low-latency, voice-first computer-use agent for Hyprland, inspired by OpenAI's Skydive. Talk, and it clicks, types, codes and fills in forms. Talk again to redirect it, or say "stop". It runs on your signed-in Claude Code CLI, so no API key is needed.

    ./setup-voice.sh        # once: on-device speech models, about 1.3 GB
    ./setup-vscode.sh       # once: the VS Code bridge, for coding by voice
    go build -o swoop .
    ./swoop                 # listen, act, answer in a panel at the side; typing works too
    ./swoop --dry-run       # the same, but only prints the actions
    ./swoop -brain=off      # the fast model alone, without a planner alongside
    ./swoop stop            # bind to a key: halt
    ./swoop mute            # bind to a key: microphone on/off
    ./swoop mics            # microphones and their levels; add a name to choose one

For web pages, switch on remote debugging once at `brave://inspect/#remote-debugging` (or `chrome://`), and click Allow when the browser asks. While it is on, other programs on your computer can ask for the same access. Without it, swoop falls back to looking at the screen.

`-via api` uses the Claude API directly instead of the CLI (`ANTHROPIC_API_KEY` or `ant auth login`).

## How it works

    microphone -> stop-word spotter --------------------------> halt
               -> streaming recogniser -> second recogniser --> fixed phrase? done in milliseconds
                                                              \-> hands (Haiku) act at once
                                                              \-> planner (Sonnet) thinks alongside
    side panel <- reply                 what changed, as text or a screenshot <- actions

- **As little model as possible.** Each request stops at the first step that can handle it:
  1. fixed phrases, spoken code, and apps called by name: no model, milliseconds;
  2. *habits*: a request that a model carried out twice in the same way, with steps that are safe to repeat, is replayed without one. Say "no" or "undo" right after and it is forgotten. They are in `~/.local/state/swoop/habits.json`;
  3. Haiku alone, for direct commands. It can ask for advice while it works;
  4. Haiku, with a second Haiku that decides alongside whether the planner is needed. For most requests it is not, which makes them about three times cheaper;
  5. Haiku with Sonnet beside it, for what needs judgement. Haiku starts at once and never waits. Sonnet either steps aside, gives a one-line hint, answers outright (which cancels Haiku), or plans the work and checks the result;
  6. Opus, only when the planner's own advice did not help or a result was sent back twice.
- **Filler is ignored.** "Okay" and "wow" neither start work nor interrupt it, unless swoop just asked a question.
- **Apps over pixels.** VS Code and the browser describe themselves in text and take exact commands, so no screenshot is sent. Windows, workspaces and monitors go through Hyprland's socket, media players through MPRIS, and system settings through an allowlisted part of the `omarchy` command, which the models can search. They are also told the time, volume, brightness, battery, theme, what is playing, and which windows are minimised, hidden or on another workspace. Everything else is mouse, keyboard and screenshots.
- **Speech stays local.** A streaming model shows words as you speak. A second one hears each sentence again, primed with the names in the open file or page. Where they disagree, Claude gets both versions.
- **Fixed phrases skip the model**: "go to line forty two", "delete lines ten to fifteen", "undo", "save", "run it", "workspace three", "move Spotify to the laptop screen", "close the terminal", "volume to forty", "next song", "scroll down" and then "more". See `internal/grammar`.
- **Jobs that go on.** "Keep playing until it ends", "tell me when the build is done", "go through the list". Between steps no model runs: swoop compares the screen a few times a second and wakes Haiku when something changes, less and less often if there turns out to be nothing to do. You can talk to it meanwhile: the goal and wishes like "don't ask me" are kept for the whole job, "check now" makes it look at once and more often from then on, and a misheard phrase does not end it. "Stop" does, and "continue" within a quarter of an hour takes it up again. Moving the mouse only pauses such a job: it goes on once the mouse has been still for five seconds. It ends by itself after two hours (`max-job = 5h`) or when 95% of your Claude plan's 5-hour limit is used.
- **Mute.** Click the microphone on the panel, or bind `swoop mute` to a key. While muted it cannot hear "stop" either; the mouse, Ctrl+C and `swoop stop` still work.
- **Shared context.** What swoop does without a model is passed on with the next request, so "undo that" means something. "No, that doesn't look good" is tied to the last request and its result. After an interruption the model is told what was already carried out.
- **Unfinished sentences get more time.** A known command ends after 0.4 s of silence, any other sentence after 0.8 s (`patience = 1s` in the settings if you are still cut off), and one that breaks off, like "can you open my", after 2 s.

## Coding by voice

Spoken code is turned into text inside VS Code, with names from the open file and the language server, mostly in under 0.1 s and without a model:

| Say | Get |
| --- | --- |
| "fmt dot print line hello world" | `fmt.Println("hello world")` |
| "if error is not nil" | the whole `if err != nil { return err }` |
| "for i from zero to ten", "for each item in items" | the loop, with the cursor in its body |
| "function add with a int and b int returning int" | `func add(a int, b int) int { }` |
| "retry limit colon equals five" | `retryLimit := 5` |
| "public static void main" (Java) | the whole method |

A grey preview shows the code while you speak, and one "undo" takes a phrase back. If a member does not exist ("fmt dot format"), the list of those that do opens. Go, Python, Java, JavaScript and TypeScript are supported. What does not clearly read as code goes to Claude. "Start dictation" treats everything as code, new names included; begin with "Claude" for anything else, and end with "stop dictation". The parser is `vscode/dictate.js`.

With VS Code focused you can dictate code ("public static void main"), navigate ("go to the greet method"), edit ("make max retries five"), create, find, search and rename, use the clipboard and suggestions, debug, and run commands in the terminal. Commands that can destroy or publish something are only typed in; say "run it" to run them.

## Models and cost

`./swoop config` creates `~/.config/swoop/config` and shows it:

| Setting | Default | Role |
| --- | --- | --- |
| `executor` | `claude-haiku-5-5` | acts |
| `triage` | `claude-haiku-5-5` | decides whether the planner is needed; `off` always asks the planner |
| `planner` | `claude-sonnet-5-6` | plans and checks; `off` for none |
| `advisor` | `claude-opus-5-6` | only when the others are stuck; `off` for none |

With `planner = gemini-helium-low`, Helium plans through Google's `agy` CLI and its plan. It cannot see, so Haiku describes the screen to it in words. In our tests it was as accurate as Sonnet, but slower. The screen's text and your recent requests then go to Google, and `agy` keeps its conversations under `~/.gemini`. It runs in an empty folder with its commands, files, web and browser denied. It cannot be the executor.

Every other flag works there too, and flags on the command line win. Any of the four can be `deepseek/deepseek-flash` (needs `DEEPSEEK_API_KEY`) or `openrouter/MODEL` (needs `OPENROUTER_API_KEY`); your screen is then sent to that provider. These two routes are only tested against a fake server so far.

`./swoop usage` shows what your requests cost at list prices and how much of your Claude plan is used, and of `agy`'s if that is the planner.

To compare models: `SWOOP_LIVE=1 SWOOP_MINDS="claude-haiku-5-5 claude-sonnet-5-6" go test ./internal/agent -run 'LiveMinds|LiveAim|LiveChoose' -v`. `opencode/MODEL` goes through the OpenCode CLI, `gemini…` through agy, and `jev` (LiveChoose only) needs `TYPESAFE_API_KEY`.

## Layout

| Package | Role |
| --- | --- |
| `internal/loop` | how models, desktop and user take turns; knows no specific model, app or system |
| `internal/agent` | the models (`Hands`, `Mind`) and the desktop (`World`) behind it |
| `internal/apps` | programs driven through their own interface: `code`, `browser` |
| `internal/ui` | the panel and pointer; a new system needs one new `Screen` |
| `internal/voice`, `speech`, `grammar` | hearing, and commands that need no model |
| `internal/wl`, `screen`, `input`, `hypr` | Wayland and Hyprland, in pure Go |
| `vscode` | the bridge extension |

`swoop bench` measures the local part; `-trace FILE` logs every turn.

## Safety and privacy

It drives your real desktop. "Stop", moving the mouse, Ctrl+C or `swoop stop` halts it and releases held buttons. A job that goes on resumes after the mouse has rested, so end those with "stop", Ctrl+C or `swoop stop`.

Enforced in code:
- Passwords, card numbers, codes and the like in web forms are never read out of the page or filled in, also after "show password", and no screenshot is taken while one is readable. This needs the browser connection above, and goes by each field's type and name, so an oddly named field can slip through.
- In VS Code, the contents of `.env`, key and credential files are withheld, but a terminal command you ask for can still print them.
- The `omarchy` tool cannot install, remove, reset or reveal passwords. Shutting down, rebooting and logging out need those words from you.
- File edits stay inside the open folder.

Only instructions to the model, not limits: asking before sending, buying or deleting. Actions run before a reply is complete, so one that is cut off may already have acted.

What leaves the machine: your words as text, and what is on show, to Claude, and to any other provider you choose above. What stays: audio, which is not kept unless you set `record = true` (then the last 500 recordings are in `~/.local/state/swoop/voice`, and `swoop voice` lists them), and a list of your requests and replies in `~/.local/state/swoop/history.jsonl`, of which the planner is shown the last 30 (`-history=false` turns this off).

## Limits

- English only. The microphone is open while swoop runs, so use `swoop mute` around other conversations.
- A lone "stop" is caught about 9 times in 10, "okay, stop" 12 in 12. For certainty, move the mouse.
- Outside VS Code and the browser it is vision only, and turn-based, so it cannot follow moving targets.
- Rotated and 10-bit outputs are unsupported. Text outside the US layout needs `wtype`.

## Tests

`go test ./...` runs the real binary against a scripted model server in headless sway, VS Code and Brave in throwaway profiles, so it never touches your session. `SWOOP_LIVE=1` adds tests against your real Claude CLI, which use a little of your plan.
