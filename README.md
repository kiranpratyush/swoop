# swoop

Talk to your computer and it does the work: it clicks, types, fills in forms, codes and answers. Talk again to change its mind, or say "stop". A small, fast, voice-first computer-use agent for **Linux** (Hyprland) and **Windows**, in one Go binary, on the Claude or Copilot subscription you already have. Inspired by OpenAI's Skydive, and not affiliated with OpenAI, Anthropic or GitHub.

> [!WARNING]
> **Not production ready.** This is an experiment. It moves your real mouse and types on your real keyboard, with everything you are signed in to, and it makes mistakes. Watch it while it works, and do not leave it alone with anything you cannot undo. See [Safety and privacy](#safety-and-privacy) and [Limits](#limits).

DEMO

## Install

You need [Go](https://go.dev/dl/) 1.27 or newer, about 2.5 GB of disk and 2 GB of free memory for the speech models, and one of:

- [Claude Code](https://claude.com/claude-code), signed in (run `claude` once). This is the default.
- [GitHub Copilot CLI](https://github.com/github/copilot-cli), signed in. See [Models and cost](#models-and-cost).
- An Anthropic API key, with `-via api`.

### Linux

Hyprland is what it is built for, and [Omarchy](https://omarchy.org) gets the most out of it. Other wlroots compositors such as sway show and control the screen, but not windows and workspaces. GNOME, KDE and X11 do not work.

    # Arch, Omarchy
    sudo pacman -S --needed go gcc pkgconf libxkbcommon libpulse wtype
    # Debian, Ubuntu
    sudo apt install gcc pkg-config libxkbcommon-dev pulseaudio-utils wtype

    git clone https://github.com/kiranpratyush/swoop && cd swoop
    go build -o swoop .
    ./swoop setup           # once: speech models (1 GB), and the VS Code bridge
    ./swoop

Keys worth binding, for example in `~/.config/hypr/hyprland.conf`:

    bind = SUPER, F9,  exec, /path/to/swoop stop
    bind = SUPER, F10, exec, /path/to/swoop mute
    bind = SUPER, F11, exec, /path/to/swoop type

### Windows

Windows 10 (2004) or newer, 64-bit. The easy way is the build that GitHub makes from every change: open the latest green run of [the windows workflow](https://github.com/kiranpratyush/swoop/actions/workflows/windows.yml), download `swoop-windows` (you must be signed in to GitHub), unpack it and, in that folder:

    .\swoop.exe setup       # once: speech models (1 GB), and the VS Code bridge
    .\swoop.exe

It is not signed, so SmartScreen asks first. To build it yourself you also need a C compiler on the `PATH`, such as [MinGW-w64](https://www.mingw-w64.org), and the DLLs of the speech library beside the program. The [workflow](.github/workflows/windows.yml) shows the four lines that do it.

The Windows part is tested on GitHub's Windows machine, not yet in daily use. What differs: it cannot tell a laptop's own screen from others, go to a desktop by number or see what is playing, and Windows does not let it touch programs that run as administrator.

### Both

**Web pages:** switch on remote debugging once at `brave://inspect/#remote-debugging` (or `chrome://`, `edge://`), and click Allow when the browser asks. swoop then reads pages and fills in forms directly. While it is on, other programs on your computer can ask for the same access. Without it, swoop looks at the screen.

## Use

| | |
| --- | --- |
| `swoop` | listen, act, and answer in a panel at the side |
| `swoop "TASK"` | do one thing and exit |
| `swoop type` | type to it in the panel; the keyboard button there does the same |
| `swoop mute` | microphone off and on; the microphone button does the same |
| `swoop stop` | halt; so do "stop", moving the mouse and Ctrl+C |
| `swoop mics [NAME]` | show microphones and levels, or choose one |
| `swoop usage` | what your requests cost |
| `swoop config` | the settings file |
| `swoop -dry-run` | print actions without doing them |

Things to say:

- "Find me a nonstop flight from Berlin to Lisbon on the twelfth of March." While it works: "Actually, make that the fifteenth."
- "Which three stories on this page have the most comments?"
- "Fill in this form with the details from the other window."
- "Go through all pages of this list and save name, price and link to a file."
- "Tell me when the build is done."
- "Move Spotify to the laptop screen", "volume to forty", "workspace three".

## How it works

    microphone -> stop-word spotter --------------------------> halt
               -> streaming recogniser -> second recogniser --> known command? done in milliseconds
    typed line ----------------------------------------------\\-> hands (Haiku) act at once
                                                              \\-> planner (Sonnet) thinks alongside, if needed
    side panel <- reply                 what changed, as text or a screenshot <- actions

- **As little model as possible.** Simple commands ("undo", "save", "scroll down"), spoken code and apps called by name take milliseconds and no model. What they do not recognise goes to a model, so they save time and decide nothing. A request that a model carried out twice in the same way, with steps that are safe to repeat, is replayed without one.
- **The fast model never waits.** Haiku acts from the first moment, and its actions run while it is still writing. A second Haiku decides alongside whether the planner is worth asking. For most requests it is not. If it is, Sonnet gives a hint, takes over, or checks the result. Opus is asked only when they are stuck.
- **Apps over pixels.** VS Code and the browser describe themselves in text and take exact commands, so no screenshot is sent. Windows and monitors go through the system. Everything else is mouse, keyboard and screenshots.
- **The agent decides, tools are plain.** Tools are small and know no site, language or job. To gather a long list, for example, the model picks one entry, `keep` collects all that look like it, with their links, and `{{kept}}` puts them where they belong, without the model copying a line.
- **Jobs that go on.** "Tell me when the build is done", "keep playing until it ends". Between steps no model runs: swoop compares the screen and wakes the model when something changes. You can talk to it meanwhile. Moving the mouse only pauses such a job, "stop" ends it, and "continue" takes it up again. It ends by itself after two hours (`max-job = 5h`) or at 95% of your Claude plan's 5-hour limit.
- **Speech stays on your machine.** A streaming model shows words as you speak, and a second one hears each sentence again, primed with names from the open file or page.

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

`swoop config` creates the settings file (`~/.config/swoop/config`, on Windows `%APPDATA%\swoop\config`) and shows it:

| Setting | Default | Role |
| --- | --- | --- |
| `executor` | `claude-haiku-5-5` | acts |
| `triage` | `claude-haiku-5-5` | decides whether the planner is needed; `off` always asks the planner |
| `planner` | `claude-sonnet-5-6` | plans and checks; `off` for none |
| `advisor` | `claude-opus-5-6` | only when the others are stuck; `off` for none |

With `planner = gemini-helium-low`, Helium plans through Google's `agy` CLI and its plan. It cannot see, so Haiku describes the screen to it in words. In our tests it was as accurate as Sonnet, but slower. The screen's text and your recent requests then go to Google, and `agy` keeps its conversations under `~/.gemini`. It runs in an empty folder with its commands, files, web and browser denied. It cannot be the executor.

**Copilot:** `executor = copilot` (or `copilot/MODEL`) runs on your GitHub Copilot subscription instead of Claude; the other three can be set the same way. swoop gives it only its own tools. In three live trials two went well and one was refused by Copilot's service. swoop signs it in with your `gh` login when there is one.

Every other flag works there too, and flags on the command line win. Any of the four can be `deepseek/deepseek-flash` (needs `DEEPSEEK_API_KEY`) or `openrouter/MODEL` (needs `OPENROUTER_API_KEY`); your screen is then sent to that provider. These two routes are only tested against a fake server so far.

`swoop usage` shows what your requests cost at list prices and how much of your Claude plan is used, and of `agy`'s if that is the planner.

To compare models: `SWOOP_LIVE=1 SWOOP_MINDS="claude-haiku-5-5 claude-sonnet-5-6" go test ./internal/model -run 'LiveMinds|LiveAim|LiveChoose' -v`. `opencode/MODEL` goes through the OpenCode CLI, `gemini…` through agy, and `jev` (LiveChoose only) needs `TYPESAFE_API_KEY`.

## Layers

Each knows only the one below it through an interface, so the loop can be put on top of something else, and a new system needs nothing above `platform`.

| Layer | Packages | Knows |
| --- | --- | --- |
| Agent loop | `internal/loop` | how models, tools and the user take turns; no model, app or system |
| Models | `internal/model` | Claude CLI, Copilot CLI, API, agy |
| Tools | `internal/tool`, `internal/desktop`, `internal/apps/{browser,code}` | what an agent can do |
| Platform | `internal/platform`, and under it `linux` and `windows` | screens, input, windows, panel, sound |
| Hearing | `internal/voice`, `speech`, `grammar` | speech, and commands that need no model |
| Panel | `internal/ui` | what the panel and pointer look like, on any system |

`internal/sim` is a desktop made of text, for measuring how well a model does as told without a screen. `swoop bench` measures the local part, and `-trace FILE` logs every turn.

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
- It does not always do as told: in our 36 text-only trials with many conditions, Haiku met all of them in 34 to 36, depending on the version.
- Outside VS Code and the browser it goes by sight, and in turns, so it cannot follow moving targets.
- On Linux, rotated and 10-bit outputs are unsupported.
- It has been used daily by one person, on one machine.

## Tests

`go test ./...` runs the real binary against a scripted model server in headless sway, VS Code and Brave in throwaway profiles, so it never touches your session. `SWOOP_LIVE=1` adds tests against your real Claude CLI, which use a little of your plan. [Linux](.github/workflows/linux.yml) and [Windows](.github/workflows/windows.yml) are tested on GitHub with every change, Windows on a real desktop. The demo is recorded by `TestFilm…` in `internal/e2e`.
