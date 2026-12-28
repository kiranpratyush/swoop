# Roadmap

Ideas for swoop that nobody has started. None of this is promised or built. Each entry says what it is for, where in the code it begins, and when it is done, so that one can be picked up later without working it all out again.

Two sources: agent patterns that swoop does not have yet, and Microsoft's papers on UFO, a desktop agent for Windows that has much the same job ([what they found](#what-ufo-teaches)).

[The longer road](ROADMAP-LONG.md) says where all this could lead when models are much faster, and how to measure it.

New to the code? Read [How swoop works](ARCHITECTURE.md) first, above all [part 17](ARCHITECTURE.md#17-contribute-find-your-way-and-send-your-change-in).

## At a glance

In the order I would take them. Size: S is a few days, M one to three weeks, L more, in spare time. These are guesses.

| | Feature | You notice | You learn | Size |
| --- | --- | --- | --- | --- |
| 1 | [Look again before each click](#1-look-again-before-each-click) | Fewer clicks on the wrong thing | Checking what was assumed | S |
| 2 | [Commands in a box](#2-commands-in-a-box) | An approved command can do less harm | Namespaces, least privilege | S |
| 3 | [Record and replay](#3-record-and-replay) | Nothing at first, but it makes the rest measurable | Tracing, regression tests for models | M |
| 4 | [Jobs that survive a restart](#4-jobs-that-survive-a-restart) | "Tell me when it is done" still works after a crash | Logs, recovery, idempotency | M |
| 5 | [Read native programs](#5-read-native-programs) | Fewer pictures, fewer misses outside the browser | Accessibility interfaces | M |
| 6 | [Notes on how programs work](#6-notes-on-how-programs-work) | Fewer wrong turns in programs you use often | Retrieval, and when memory hurts | M |
| 7 | [Tools from other MCP servers](#7-tools-from-other-mcp-servers) | Your calendar or issues without the screen | Tool discovery, trust | M |
| 8 | [Helpers that work in parallel](#8-helpers-that-work-in-parallel) | "Compare these three laptops" is done sooner | Task graphs, cancelling, budgets | L |
| 9 | [A desktop of its own](#9-a-desktop-of-its-own) | swoop works while you use mouse and keyboard | Compositors, isolation | L |

3 comes before the larger ones because without it nobody can say whether they helped. 4 should come before 8: helpers that are lost in a crash are the same problem several times over.

## The features

### 1. Look again before each click

**Now.** A model may write five actions in one go. swoop waits for the screen between them and stops at the first error. But a click by place is carried out wherever it was aimed, even if a dialog has opened there since.

**Idea.** Before the second and later clicks of a batch, compare the surroundings of the target with the picture that the model saw. If they are very different, do not click. Stop the batch and say what happened: "something else is there now", with a new picture.

**Begin at** `point` and the click tools in [`tools.go`](../internal/desktop/tools.go). `Desktop.seen` holds the last picture, and `DiffIn` in [`frame.go`](../internal/screen/frame.go) compares a part of two.

**Mind.** Often the change is what the model wanted: click a menu, then the entry that it knows will be there. So begin by only writing down how often this would have stopped a batch, and whether it would have been right. Block only if the numbers are good.

**Done when** a test in [`internal/e2e`](../internal/e2e) opens a dialog in the middle of a batch and the click does not land in it, and the 15 everyday tasks take no more turns than before.

### 2. Commands in a box

**Now.** Every command needs your approval, but once approved it can do whatever you can.

**Idea.** On Linux, run it in [bubblewrap](https://github.com/containers/bubblewrap): the project folder can be written, the rest of the system only read, folders with keys and passwords are not there at all, and there is no network. The question shows what the command may do. If it needs more, the model asks for it, and you see that in the question.

**Begin at** `run` in [`command.go`](../internal/command/command.go), where the command is started, and `ask` beside it for what you are shown.

**Mind.** Many harmless commands need the network or a cache in the home folder (`git push`, `npm install`, `go build`). If the box gets in the way too often, people switch it off. If `bwrap` is missing, say so, and never run without the box in silence. Windows has nothing as simple, so it stays as it is there.

**Done when** tests show that a command in the box cannot read `~/.ssh`, cannot write outside its folder and cannot reach the network, and that "stop" still ends everything it started.

### 3. Record and replay

**Now.** `history.jsonl` has the names and times of actions, on purpose without what was typed or seen. `TestLiveBench` runs real models on tasks made for it. A real request that went wrong cannot be tried again.

**Idea.** With a switch that is off by default, keep everything about a request: each picture, each note, each answer. Then two things become possible. *Look*: go through it step by step. *Replay*: give the same pictures to another model or prompt, and compare what it would have done at each step, without touching anything.

**Begin at** the interface `Env` in [`tool.go`](../internal/tool/tool.go): one that wraps another and writes down what passes, and one that reads it back. [`sim`](../internal/sim) shows what an `Env` without a screen looks like.

**Mind.** This holds pictures of your screen. Keep it on this computer, mode `0o600`, delete it after some days, and record nothing while `Private` is true. A replay is only right up to the first step that differs: after that the recorded pictures no longer fit, so compare single steps and not whole runs.

**Done when** a request that went wrong can be replayed with a changed prompt, and the test suite has a few such recordings, made in the test desktop and not on a real one.

### 4. Jobs that survive a restart

**Now.** A job that goes on lives in the struct `job` in [`long.go`](../internal/loop/long.go): the goal, what you said since, and notes. That is already all a fresh model needs. But it is only in memory, so it is gone when swoop ends.

**Idea.** Write each change of the job to a file as it happens. At the next start, say "I was still waiting for the build. Go on?"

**The hard part.** swoop dies after pressing *Send*, but before noting it. Was it sent? Doing it again may send twice; not doing it may lose it. So note an action *before* it is done and again *after*. One that has a beginning and no end is uncertain, and then:

- looking, waiting, scrolling: simply do it again
- anything else: look at the screen first and let the model judge
- sending, buying, deleting: ask you

`Traits.Again` in [`traits.go`](../internal/tool/traits.go) already says which actions are safe to repeat for habits. UFO³ has the same rule for messages between its machines: those that are not idempotent must not be sent again without coordination.

**Mind.** Never carry on by itself after a restart: the screen is another one by now. The notes can hold private things, so the file needs the same care as the history. A half-written last line must not break the start.

**Done when** a test kills swoop at each point of a job (before, during and after an action) and in none of them something is done twice or a job is lost in silence.

### 5. Read native programs

**Now.** The browser and VS Code describe themselves in words. Everything else is pictures.

**Idea.** Most programs already tell screen readers what they show: buttons, fields, names, places. On Windows this is UI Automation, on Linux AT-SPI. A plugin that reads it can give the model a list like the one for web pages, and click by name rather than by place.

**Begin at** [`apps.App`](../internal/apps/apps.go) and [exercise 3](ARCHITECTURE.md#exercise-3-let-another-program-describe-itself-an-evening). The list that [`page.js`](../internal/apps/browser/page.js) makes is a good pattern for the form.

**Mind.** Do not trust it alone. In one of UFO²'s two benchmarks more than 62% of the failures came from controls that could not be found this way, LibreOffice being an example. So send the list *and* a picture at first, and leave the picture out only for programs that have proved reliable. Reading must be quick, as it happens at every look: set a limit, about 50 ms, and go on without the list if it takes longer.

**Done when** a form in a native program is filled in without a miss in ten of ten runs, in fewer tokens than with pictures alone.

### 6. Notes on how programs work

**Now.** The planner sees your last 30 requests, whatever they were about. Habits repeat short, safe steps word for word. Nothing is learned in between.

**Idea.** A folder of short texts, one for each program: "in Impress, hold alt while dragging or it snaps to the grid". When that program is in front, its text goes along with the request. You can read, change and delete each one.

**Begin at** a folder of plain files, chosen by the program's name. No search, no database. If there are ever more than fit, think about searching.

**Mind.** This can make things *worse*. In UFO², written help helped in every test, but with one of the two models, notes that the agent had made from its own earlier runs lowered success on one benchmark from 25.3% to 20.8%. So texts written by people come first. If swoop is to write its own, it should propose them and you accept them.

**Done when** the everyday tasks show fewer turns with the notes than without, and no task got worse.

### 7. Tools from other MCP servers

**Now.** `swoop mcp` offers swoop's `make` to other agents. swoop cannot use the tools of others.

**Idea.** Name a server in the settings, and its tools are there like swoop's own: calendar, mail, issues, music. That is quicker than doing it by mouse, and exact.

**Begin at** a new plugin in [`plugins.go`](../internal/plugins/plugins.go). It speaks the client's side of what [`serve.go`](../internal/tool/serve.go) speaks as a server, and turns each foreign tool into a `tool.Tool`.

**Mind.** The description of a foreign tool is text by a stranger that goes into the prompt. What it returns can also try to give the model orders. So nothing is allowed by default: a tool asks (`Traits.Ask`) until you have said in the settings that it need not. And every tool costs tokens in every turn: twenty new ones make each request slower. Let the user pick the tools by name.

**Done when** a test server's tool can be called, one that hangs or dies does not hold up swoop, and a tool that was not allowed asks first.

### 8. Helpers that work in parallel

**Now.** The planner thinks beside the hands, but only one of them does anything. "Compare these three laptops" is done one page after the other.

**Idea.** The planner splits a request into parts. Those that only read go to helpers, all at the same time. When they are back, one model puts it together. Helpers have no mouse and no keyboard, only pages that they read in tabs of their own.

**Begin at** a second `tool.Env` that has only the reading part of the browser. The models need no change, as they know nothing but the `Env`.

**From UFO³.** It writes a request down as a graph: what has to wait for what. All that waits for nothing runs. While the plan is being changed, nothing new is started, so that no part runs by an old plan. Its own tests also show what to expect: with 55 tasks made for it, 1.72 parts ran at the same time on average, and the whole was 31% quicker. Most requests cannot be split at all.

**Mind.** Set a limit for helpers, turns and money, for all of them together. "Stop" must end every one. If one fails, the others' results are still worth having.

**Done when** a comparison of three pages takes clearly less time than now and is right as often, and requests that cannot be split are not slower.

### 9. A desktop of its own

**Now.** With two screens swoop works on one of them. But there is one pointer and one keyboard focus, so you take turns, and with one screen you wait.

**Idea.** Give swoop a desktop that you do not see, with a pointer and focus of its own, and show it small in a corner. UFO² does this with a second Windows session.

**Begin at** the tests: `setup` in [`e2e_test.go`](../internal/e2e/e2e_test.go) already starts an invisible sway and runs swoop in it. The question is whether that can be a good place for real work.

**Mind.** Your open windows are not there, and a browser cannot use the same profile twice, so swoop would not be signed in to anything. This may well decide whether it is worth building. Find that out in a day, by hand, before writing any code. UFO² gives no measurements for its own version.

**Done when** the trial says yes: three real requests done in there while you go on typing.

## What UFO teaches

Three papers by Microsoft, all with open code:

- [UFO](https://arxiv.org/abs/2402.07939) (February 2024): one agent picks the program, another works in it.
- [UFO²: The Desktop AgentOS](https://arxiv.org/abs/2504.14603) (April 2025): deeper into Windows, tested on more than 20 programs.
- [UFO³: Weaving the Digital Agent Galaxy](https://arxiv.org/abs/2511.11332) (November 2025): many devices, one plan.

| In UFO | What they measured | In swoop |
| --- | --- | --- |
| Several actions per answer, each checked before it is done | Up to 51.5% fewer steps, on 10 tasks | Several actions: yes. The check: [1](#1-look-again-before-each-click) |
| A program's own interface before the mouse | With the model o1, 16.0 steps became 6.6, and success on office tasks went from 16.3% to 24.5% | Yes, for the browser and VS Code. More: [5](#5-read-native-programs), [7](#7-tools-from-other-mcp-servers) |
| Reading controls from the system, and finding the rest in the picture with a second model | With o1, 24.5% became 28.6%; with GPT-4o no gain in that test. About 1 second more per step | The first half: [5](#5-read-native-programs). The second: see below |
| Help texts, and notes from earlier runs | Help texts always helped, own notes not always | [6](#6-notes-on-how-programs-work) |
| A second desktop for the agent | Nothing | [9](#9-a-desktop-of-its-own) |
| Waiting for your consent before risky steps | Nothing | Yes, for commands and terminals, and enforced by code. For sending and buying it is only asked of the model |
| A plan as a graph, with parts in parallel | 31% less time | [8](#8-helpers-that-work-in-parallel) |
| A model that leads and others for single programs | Part of the whole, not measured alone here | The planner and the hands are close to it |

**How to read these numbers.** They show a direction, not what swoop would gain. The models are older, some tests had only 10 tasks, and the help texts were written for the very tasks that were tested. The best version of UFO² completed about a third of the tasks.

## Left out on purpose

- **A coding agent.** Claude Code and others do this well, and swoop can already ask for commands and work in VS Code.
- **Many computers with one plan**, as in UFO³. swoop is for the one in front of you.
- **A second model that finds buttons in pictures.** UFO²'s costs about a second for each step, on a server's graphics card. A whole turn here takes little longer than that.
- **Special rules for single websites.** See [the second rule](ARCHITECTURE.md#the-second-rule-the-model-decides-the-tools-are-plain).

## When you take one on

1. Read its *Mind* first, and try the cheapest thing that could show that it is not worth it.
2. Measure before you change anything: [Is it better now?](ARCHITECTURE.md#is-it-better-now)
3. Build the smallest version that meets *Done when*.
4. Move the entry from here into the [architecture guide](ARCHITECTURE.md), with what you found out. If it was not worth it, write down why under *Left out on purpose*: that saves the next one the work.
