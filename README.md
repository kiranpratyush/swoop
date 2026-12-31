# swoop

Talk to your computer and it does the work: it clicks, types, fills in forms, codes and answers. Talk again to change its mind, or say "stop". A small, fast, voice-first computer-use agent for **Linux** (Hyprland) and **Windows**, in one Go binary, on the Claude, Copilot or Google plan you already have. Inspired by OpenAI's Skydive, and not affiliated with OpenAI, Anthropic or GitHub.

> [!WARNING]
> **Not production ready.** This is an experiment. It moves your real mouse and types on your real keyboard, with everything you are signed in to, and it makes mistakes. Watch it while it works, and do not leave it alone with anything you cannot undo. See [Safety and privacy](#safety-and-privacy) and [the trade-offs](TRADEOFFS.md).

![Demo: swoop finds a walking route, looks up Voyager 1, reads Hacker News and the Go release notes, writes code by voice, and plays a drawing game](docs/demo.webp)

This is the whole demo, without sound. [With sound](https://github.com/kiranpratyush/swoop/releases/download/v0.1.0/swoop-demo.mp4) (2:22, MP4).

<details>
<summary>Two swoops play skribbl.io against each other (1:06)</summary>

![Two swoops draw and guess in a private room](docs/game.webp)

[With sound](https://github.com/kiranpratyush/swoop/releases/download/v0.1.0/swoop-game.mp4)

</details>

## Install

First, an agent for swoop to run on, signed in: [Claude Code](https://claude.com/claude-code), [GitHub Copilot CLI](https://github.com/github/copilot-cli) or Google's `agy`. Any of them can do all the work, or one can act while another plans. Setup finds what you have. You also need about 2.5 GB of disk, and 2 GB of free memory while it runs.

**Linux** (Hyprland, at its best on [Omarchy](https://omarchy.org))

    curl -fsSL https://raw.githubusercontent.com/kiranpratyush/swoop/main/install.sh | bash

**Windows** 10 (2004) or newer, in PowerShell

    irm https://raw.githubusercontent.com/kiranpratyush/swoop/main/install.ps1 | iex

Both fetch the [latest release](https://github.com/kiranpratyush/swoop/releases/latest), check it, install it for your user only, and walk you through setup: your agent, the speech models (1 GB), VS Code and the microphone. Then:

    swoop

or, on Linux, click swoop among your apps. It then runs without a terminal: the panel appears, and a second click opens the line to type in. What it logs is in `~/.local/state/swoop/app.log`.

Run the same line again to update, and `swoop setup` to go through setup again.

To install from source on Linux, which also gives you what is newer than the last release:

    git clone https://github.com/kiranpratyush/swoop && swoop/install.sh

It installs what is missing from the system (with `sudo`, on Arch and Debian), builds swoop, and adds the icon. After `git pull`, run it again to update. `swoop/install.sh --remove` takes swoop away, but leaves your settings and the speech models.

### Keys

These work anywhere while swoop runs, in Hyprland and on Windows:

| | |
| --- | --- |
| `Ctrl+Alt+Enter` | type to swoop instead of speaking; Enter sends, Esc closes |
| `Ctrl+Alt+M` | microphone off and on |
| `Ctrl+Alt+Backspace` | stop what it is doing |

The panel has buttons for the same. To change a shortcut, set `key-type`, `key-mute` or `key-stop` in the settings (`swoop config`), or `off` for none. One that another program already uses is left alone, and swoop says so. On other desktops, bind `swoop type`, `swoop mute` and `swoop halt` yourself.

### Web pages

Switch on remote debugging once at `brave://inspect/#remote-debugging` (or `chrome://`, `edge://`), and click Allow when the browser asks. swoop then reads pages and fills in forms directly. While it is on, other programs on your computer can ask for the same access. Without it, swoop looks at the screen.

## Use

| | |
| --- | --- |
| `swoop` | listen, act, and answer in a panel at the side |
| `swoop "TASK"` | do one thing and exit |
| `swoop type` | type to it in the panel; the Type button there does the same |
| `swoop mute` | microphone off and on; the microphone button does the same |
| `swoop trust` | do everything without asking for approval, or ask again |
| `swoop halt` | end what it is doing; so do "stop", moving the mouse and the Stop button |
| `swoop stop` | the same, and end swoop itself if it is doing nothing; so does Ctrl+C |
| `swoop mics [NAME]` | show microphones and levels, or choose one |
| `swoop usage` | what your requests cost |
| `swoop setup` | go through setup again |
| `swoop config` | the settings file |
| `swoop -dry-run` | print actions without doing them |

Things to say:

- "Find me a nonstop flight from Berlin to Lisbon on the twelfth of March." While it works: "Actually, make that the fifteenth."
- "Which three stories on this page have the most comments?"
- "Fill in this form with the details from the other window."
- "Go through all pages of this list and save name, price and link to a file."
- "Tell me when the build is done."
- "Have Claude fix the failing test in brain-ink, then draw what was wrong on my page." Real work on a project goes to Claude Code, `agy`, OpenCode or Copilot, whichever you name. You can use swoop meanwhile; the result comes back by itself, and so does a question that the agent has for you. "Also add a test" goes on in the same session, and `claude --resume` in the project opens it in Claude Code itself.
- "Make a short presentation about black holes, with pictures." "Turn slide four into a diagram."
- "Draw the Eiffel Tower in Paint."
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
- **Work side by side.** With two screens, swoop asks at every start which one it may have; you keep the other. There is only one pointer and one keyboard focus, so you take turns: swoop acts when you have paused for a second, then puts both back where you had them. Moving the mouse makes it wait instead of stopping it; "stop" still ends it. Say "work on the other screen" or "stop co-working" to change that. `cowork = off` in the settings skips the question.
- **It waits for as long as things take.** After a click on a link swoop sees in the browser's bar whether a page is loading, and looks once it is there. A model that tries the same thing in vain is told to go another way.
- **Speech stays on your machine.** A streaming model shows words as you speak, and a second one hears each sentence again, primed with names from the open file or page. If you want, Gemini [listens for itself](#gemini-for-everything-and-by-ear) instead.

## Slides, diagrams and drawings

New since v0.2.0, so not in a release yet.

- **Made in one step.** The model writes a short text; swoop does the design: layout, colours, fonts, icons, charts, diagrams, pictures and animations. A login diagram took Haiku 5 to 6 seconds from request to file, a six-slide deck with pictures 10 to 17, and longer when a picture site is slow. The model sees the result and corrects single slides.
- **Seven designs**: clean, editorial, bold, technical, playful, minimal and glow, each in any colour, light or dark. 2,200 icons are built in, and the one point, bar or box that matters most can be made to stand out.
- **The text decides the layout**: cards, steps, timelines, comparisons, tables, one huge number, quotes. Diagrams can be flowcharts, sequences, states, mind maps, quadrants, cycles, funnels, pyramids, layers and Venn diagrams.
- **Ordinary files.** Presentations are `.pptx`, with real text, shapes and speaker notes that you can edit in PowerPoint, LibreOffice or Google Slides. Pictures are `.png`, `.jpg` or `.svg`. They go to your Documents folder. No office program is needed to make them, and swoop never overwrites a file you have changed.
- **Pictures** on slides come from Wikimedia Commons, Openverse and Wikipedia, with author and licence in the notes, or from a file. To draw something real by hand, swoop finds a photo with an ordinary image search in your browser and takes it from the page.
- **Your company's template.** "Put the quarterly review into our company template": swoop finds both files by name in Documents, Downloads or on the desktop, and fills the template's own layouts in one step. The original stays as it is. In a test with Haiku this took 6 seconds.
- **Drawn by hand** in any program with a canvas, such as Paint, a whiteboard or a drawing game. From a picture, swoop takes the part that matters, draws the contours first, and then looks closer at what makes it what it is, such as the eyes and mouth of a face or the dial of a watch; it can also paint the picture first, in a few colours taken from it; from memory, it draws the shapes that the model describes, and those in front hide what is behind them.

The same tools work without the rest of swoop, for any program or agent:

```sh
swoop make plan.pptx -look "editorial #8c2f39" < plan.md   # no model needed; "swoop make" alone explains the text
swoop make plan.pptx -template company.potx < plan.md      # in the design of a template
claude mcp add studio -- swoop mcp                         # make for any agent that speaks MCP
```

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

With VS Code focused you can dictate code ("public static void main"), navigate ("go to the greet method"), edit ("make max retries five"), create, find, search and rename, use the clipboard and suggestions, and debug. For anything on the command line, swoop runs the command itself and asks you first. In a folder you have not told VS Code to trust, swoop can write files but not run, debug or test anything.

If you read code in the Brain Ink desktop app, `Ctrl+Alt+J` (or "Open in Brain Ink" in the editor's menu) shows the selected lines there, and `V` in Brain Ink shows its lines in VS Code. This needs only the extension, not a running swoop.

## Tools from other programs

swoop can use any program that speaks MCP. Name it in `~/.config/swoop/mcp.json`, in the form that other agents use too:

```json
{
  "mcpServers": {
    "calendar": {
      "command": "some-calendar-mcp",
      "env": { "CALENDAR_TOKEN": "${CALENDAR_TOKEN}" },
      "about": "The user's calendar: list_events {day}, add_event {title, start}.",
      "allow": ["list_events"]
    },
    "issues": { "url": "https://example.com/mcp", "headers": { "Authorization": "Bearer ${ISSUES_TOKEN}" } }
  }
}
```

swoop asks you before it uses a tool that is not in `allow`; `"*"` allows all. A server costs one line of the instructions, so `about` is worth writing well. The rest is explained to the model, and the program started, only when it is needed. [All settings](docs/ARCHITECTURE.md#other-programs-over-mcp). Servers that want you to sign in through a browser do not work yet.

[Brain Ink](https://github.com/kiranpratyush/brain-ink) comes with its entry for this file, in `docs/swoop`. With it swoop can write in your notebooks, turn their pages and ask about them.

## Models and cost

swoop uses only the agents that the settings name, by their full paths, and never searches for one. `swoop setup` asks for them:

```ini
agent.copilot = C:\Users\me\AppData\Roaming\npm\copilot.cmd
agent.copilot-wsl = wsl: ~/.local/bin/copilot
agent.goose = "C:\Program Files\goose\goose.exe" acp
```

`claude`, `copilot` and `agy` run the models below. All of them, `opencode`, and any other agent that speaks the Agent Client Protocol take work that you hand over. With `wsl:` swoop on Windows starts one inside WSL, for work on projects there; it cannot run swoop's own models. A second one of a kind needs only a longer name, such as `copilot-wsl`.

`swoop config` creates the settings file (`~/.config/swoop/config`, on Windows `%APPDATA%\swoop\config`) and shows it:

| Setting | Default | Role |
| --- | --- | --- |
| `executor` | `claude-haiku-5-5` | acts |
| `triage` | `claude-haiku-5-5` | decides whether the planner is needed; `off` always asks the planner |
| `planner` | `claude-sonnet-5-6` | plans and checks; `off` for none |
| `advisor` | `claude-opus-5-6` | only when the others are stuck; `off` for none |

Each can come from a different provider:

| Provider | Setting | Needs |
| --- | --- | --- |
| Claude Code | `claude-haiku-5-5`, `claude-sonnet-5-6`, … | the `claude` CLI, signed in |
| GitHub Copilot | `copilot` or `copilot/MODEL` | the `copilot` CLI, signed in |
| Google agy | `gemini-4-neon-low`, `gemini-helium-low`, … (`agy models` lists them) | the `agy` CLI, signed in |
| Claude API | `via = api` | `ANTHROPIC_API_KEY` |
| DeepSeek | `deepseek/deepseek-flash` | `DEEPSEEK_API_KEY` |
| OpenRouter | `openrouter/MODEL` | `OPENROUTER_API_KEY` |

For example, Haiku acting on your Claude plan with Gemini planning on your Google plan:

    executor = claude-haiku-5-5
    planner = gemini-helium-low

What is on your screen goes to the providers you choose. Every other flag works in the settings file too, and flags on the command line win.

### Gemini for everything, and by ear

Gemini can do all of the work, and it is the only model here that can listen to you, rather than read what a recogniser made of it:

    executor = gemini-helium-low
    planner = off
    triage = off
    advisor = off
    hear = true

On 77 recordings of one person, it got 7% of the words wrong this way, against 16 to 17% for the recognisers on the computer. With `hear = true`, **recordings of what you say go to Google**. Leave that line out to send text only. "Stop" and simple commands still work on your machine, without a model.

### What it costs, and where the time goes

`swoop usage` shows what your requests cost at list prices and how much of your Claude plan is used, and of `agy`'s if you use it. It also says where the time of the last week's requests went, for every model: thinking, acting or waiting, and how many turns failed or changed nothing. [How to read it](docs/ARCHITECTURE.md#finding-out-what-is-slow).

To compare models: `SWOOP_LIVE=1 SWOOP_MINDS="claude-haiku-5-5 claude-sonnet-5-6" go test ./internal/model -run 'LiveMinds|LiveAim|LiveChoose' -v`. `opencode/MODEL` goes through the OpenCode CLI, `gemini…` through agy, and `jev` (LiveChoose only) needs `TYPESAFE_API_KEY`.

## Layers

New to this? [How swoop works, and how to build it](docs/ARCHITECTURE.md) explains everything from the beginning, with a [tiny agent](docs/mini/main.go) to start from. [What changed lately, and what it brought](docs/UPDATES-DRAW-LATENCY-RECHECK.md) has the details and the measurements. [The roadmap](docs/ROADMAP.md) lists what could come next.

Each knows only the one below it through an interface, so the loop can be put on top of something else, and a new system needs nothing above `platform`.

| Layer | Packages | Knows |
| --- | --- | --- |
| Agent loop | `internal/loop` | how models, tools and the user take turns; no model, app or system |
| Models | `internal/model` | Claude CLI, Copilot CLI, API, agy |
| Desktop | `internal/tool`, `internal/desktop` | mouse, keyboard, windows, and sharing them with the user |
| Plugins | `internal/plugin`, `internal/plugins`; `internal/studio`, `draw`, `apps/{browser,code}`, `command`, `servers` | everything else an agent can do; `without = draw, studio` in the settings leaves some out |
| Platform | `internal/platform`, and under it `linux` and `windows` | screens, input, windows, panel, sound |
| Hearing | `internal/voice`, `speech`, `grammar` | speech, and commands that need no model |
| Panel | `internal/ui` | what the panel and pointer look like, on any system |

`internal/sim` is a desktop made of text, for measuring how well a model does as told without a screen. `swoop bench` measures the local part, and `-trace FILE` logs every turn.

## Safety and privacy

It drives your real desktop. "Stop", moving the mouse, Ctrl+C or `swoop stop` halts it and releases held buttons. A job that goes on resumes after the mouse has rested, so end those with "stop", Ctrl+C or `swoop stop`.

Enforced in code:
- **Commands need your approval, every one, every time**, unless you switch on trust (below). The panel shows the exact command and its folder; click Allow, or type `yes`. A "no" may be spoken, a "yes" may not, because the voice could be a video's. While you are asked, swoop's own mouse and keyboard do nothing, so it cannot press the button. A command that is too long to show whole, or that holds invisible characters, is refused without asking. The same question comes before swoop types, presses keys, pastes or drops something in a terminal, or in a program with one, such as VS Code with its terminal open, and before it runs or debugs your project there. What you were asked and what you decided is in `~/.local/state/swoop/approvals.jsonl` (not with `-history=false`). `without = commands` in the settings takes the tool away.
- **Work for other agents needs your approval too.** The panel shows the agent, the task and the folder. After that the agent works by its own rules and with your own settings for it: swoop starts Claude Code, agy and Copilot in the mode in which they judge by themselves what is safe, and OpenCode as you have set it up, and never tells one to skip its permissions. What they want to ask you about comes up in swoop's panel, to allow or refuse like any command; "no, use make test" tells the agent that too. Say "have Claude ask me before every step" to be asked about everything. With trust switched on, that is all allowed without asking. `without = handover` takes the tool away.
- **To be asked nothing, switch on trust**: `swoop trust` turns it on and off while swoop runs, and `trust = true` in the settings starts with it. The panel then says "trusted". Commands, and typing into terminals, go ahead at once and at any length, so a page or file that talks the model into something can run commands as you. All of it is still recorded in `approvals.jsonl`, and "stop" or moving the mouse still ends it. It has no shortcut and does not listen to a voice, so that swoop cannot be led to switch it on.
- An approved command can do whatever you can: there is no sandbox yet. Variables named like keys, tokens and passwords are not passed on to it, but it can read your files, and its output goes to the model.
- Passwords, card numbers, codes and the like in web forms are never read out of the page or filled in, also after "show password", and no screenshot is taken while one is readable. This needs the browser connection above, and goes by each field's type and name, so an oddly named field can slip through.
- In VS Code, the contents of `.env`, key and credential files are withheld, but a command you allow can still print them.
- The `omarchy` tool cannot install, remove, reset or reveal passwords. Shutting down, rebooting and logging out need those words from you.
- File edits stay inside the open folder.

Not covered: on Wayland desktops other than Hyprland, swoop cannot tell which window has the focus, so typing into a terminal goes unnoticed there; and other programs that can start something, such as an application launcher or the address bar of a file manager, are not recognised.

Asked of the model, but not enforced: asking before sending, buying or deleting. Actions run before a reply is complete, so one that is cut off may already have acted.

What leaves the machine: your words as text, and what is on show, to Claude, and to any other provider you choose above. Pictures for slides are looked for at Wikimedia and Openverse, and photos to draw from in your browser, which send the search words there. With `hear = true` and a Gemini model, recordings of what you say go to Google too. What stays otherwise: audio, which is not kept unless you set `record = true` (then the last 500 recordings are in `~/.local/state/swoop/voice`, and `swoop voice` lists them), and a list of your requests and replies, with the names of the actions and their times, in `~/.local/state/swoop/history.jsonl`, of which the planner is shown the last 30 (`-history=false` turns this off). If a tool of swoop fails by a fault of its own, swoop goes on, and `crash.txt` in the same folder says where it happened, for a bug report.

## Build it yourself

You need [Go](https://go.dev/dl/) 1.27 or newer and a C compiler.

    # Arch, Omarchy
    sudo pacman -S --needed go gcc pkgconf libxkbcommon libpulse wtype
    # Debian, Ubuntu
    sudo apt install gcc pkg-config libxkbcommon-dev pulseaudio-utils wtype

    git clone https://github.com/kiranpratyush/swoop && cd swoop
    go build -o swoop . && ./swoop setup

On Windows, with [MinGW-w64](https://www.mingw-w64.org) and Git Bash, `.github/package.sh out` builds the program and puts the speech library's DLLs beside it, where they have to be: Windows has an older one of its own, which it would take otherwise.

## Tests

`go test ./...` runs the real binary against a scripted model server in headless sway, VS Code and Brave in throwaway profiles, so it never touches your session. `SWOOP_LIVE=1` adds tests against your real Claude CLI, which use a little of your plan. To see whether a change makes swoop faster or better, [run the 15 everyday tasks](docs/ARCHITECTURE.md#is-it-better-now) before and after it. [Linux](.github/workflows/linux.yml) and [Windows](.github/workflows/windows.yml) are tested on GitHub with every change, Windows on a real desktop. The demo is recorded by `TestFilm…` in `internal/e2e`.

## Licence

[MIT](LICENSE) for the source. The ready-made packages contain a GPL 3.0 library, and all libraries and speech models have their own licences, listed in [THIRD_PARTY.md](THIRD_PARTY.md).
