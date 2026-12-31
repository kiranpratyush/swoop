# Swoop Updates: Drawing, Latency, Models, Voice and Waiting

What was changed on branch `draw-and-latency` (based on `origin/main` at `acefa96`), why, and what it brought. No change knows a particular site or application. For how swoop works as a whole, see [How swoop works](ARCHITECTURE.md).

| Commit | What it did | Sections |
|---|---|---|
| `8c2eb33` | Draw better, wait less, watch only what matters | 1 to 4 |
| `ae288eb` | Claude, Copilot and agy act and plan in one way | 4, 5.1 |
| `75aaa39` | `swoop trust` | 7.1 |
| `006c8f6` | Write in new VS Code folders, leave songs alone | 6.2, 7.2 |
| `370ea97` | Let Gemini see and hear, and wait for pages as long as they take | 5, 6, 8 |

**New for users:** `swoop trust` and `trust = true`, `hear = true`, Gemini for all of the work, and the time report in `swoop usage`.

---

## 1. Ongoing Recheck & Watch Loop

### 1.1 Scoped, Animation-Aware `Desktop.Watch`
- **Problem:** `Watch` diffed the entire monitor every 400ms and latched `changed = true` on the first differing frame. Unrelated motion in another window on the same monitor (terminal logs, CLI spinners, clocks, video) repeatedly woke the model unnecessarily.
- **Change:**
  - `internal/screen/frame.go`: Added `DiffIn(a, b, within, skip, ignore...)`, `TrackAnimated(prev, cur, streak, skip, limit)`, and `TileCount(w, h)` so `Watch` can evaluate diffs inside a bounding rectangle while excluding tiles that continuously flip every tick.
  - `internal/desktop/desktop.go` & `internal/desktop/watch.go`:
    - `Desktop.noteTarget()` records the window swoop last acted in (reset on a new top-level request in `Desktop.Home()`).
    - `Desktop.watchBounds()` maps that target window to frame pixels when it is still visible and uncovered on the watched monitor (falling back to the full monitor if closed, minimized, hidden behind a fullscreen window, or on platforms without window geometry).
    - `Desktop.Watch()` tracks per-tile consecutive flip streaks (`watchAnimate = 4` ticks) so persistent spinners, clocks, and looping animations are automatically ignored instead of waking the model. A tile that comes to rest counts again.

### 1.2 Fixed Backoff & Faster Active Reaction (`Long`)
- **Problem:** The previous `earliest` formula capped backoff at `max(wait/3, 2s)`, so short waits such as `ONGOING 5` never backed off beyond 2s even across many consecutive no-op wakeups. Meanwhile, right after an active turn, waking still waited at least 2s.
- **Change (`internal/loop/long.go`):**
  - Added `backoff(wait, quiet) (earliest, latest)`:
    - Right after an active turn (`quiet == 0`): wakes as early as `fastWait` (`1s`, or `wait` if shorter) when the screen changes.
    - On consecutive no-op wakeups (`quiet >= 1`): `earliest` backs off exponentially (`2s → 4s → 8s → 16s → 32s → 60s`), and once `quiet >= 3` (`passiveLimit`), `latest` also scales up toward `maxWait` (`60s`) so idle loops stop hammering the model.

### 1.3 Passive `ONGOING` Loop Escalation (`Long` + `Pair`)
- **Problem:** `Pair`'s `STUCK:` trigger only fired when the hands took actions that changed nothing (`turns >= 2, still >= 2`). If the hands repeatedly replied `ONGOING <N>: waiting...` with **0 actions** even while the screen kept changing, `Pair` short-circuited before `review()` and the planner was never consulted.
- **Change (`internal/loop/long.go`, `internal/loop/pair.go`):**
  - `Long.Run` tracks consecutive no-op `ONGOING` stretches where `Watch` woke due to real screen changes (`passive`).
  - Every `passiveLimit` (`3`) such wakeups, `Long` appends a `passiveMark` note prompting closer inspection.
  - If the hands *still* reply `ONGOING` with `0` deeds on that stretch, `Pair` does not short-circuit — it calls `review()` with a fresh `world.Look()` so the planner can either issue `NEXT:` to break the loop or confirm `ONGOING`.

### 1.4 Removed Redundant Double-Review (`Steady` under `Pair`)
- **Problem:** `main.go` wrapped hands in `loop.Steady` even when a planner (`Pair`) was active, causing long prompts and resumed jobs to pay for a `Steady` self-check turn immediately followed by a planner `REVIEW:` turn.
- **Change (`main.go`, `internal/loop/pair.go`, `internal/loop/long.go`):**
  - `main.go` now wraps hands with `loop.Steady` only when `-planner=off`.
  - Both `Pair.Run` and `Long.Run` strip leading `DONE:` prefixes via `result()` so finished replies stay clean without `Steady`.

---

## 2. Generic Browser Input & Canvas Visibility

### 2.1 `browser` `press` Key Aliases & Focus Emulation
- **Problem:** `Browser.press` rejected desktop key names like `"Return"` (`unknown key "Return"`), sent `code: " "` instead of `"Space"` for Space, and (unlike `Browser.fill`) did not enable `Emulation.setFocusEmulationEnabled`, so CDP key/click actions could be dropped when another OS window had focus.
- **Change (`internal/apps/browser/browser.go`):**
  - Added key aliases matching `internal/keys` (`return`/`kp_enter` → `enter`, `esc` → `escape`, `del` → `delete`, `up`/`down`/`left`/`right` → arrow keys, `page_up`/`page_down` → `pageup`/`pagedown`).
  - Fixed `Space` DOM `code` to `"Space"` and added `nativeVirtualKeyCode` and `unmodifiedText` to `Input.dispatchKeyEvent`.
  - Enabled `Emulation.setFocusEmulationEnabled(true)` in both `press()` and `click()`.

### 2.2 Automatic Screenshots on Canvas-Heavy Pages (`plugin.Visual`)
- **Problem:** When a browser tab had focus, `Desktop.Observe` and `Desktop.Look` returned a text-only DOM outline (`JPEG == nil`), hiding `<canvas>` content (drawing apps, games, whiteboards, maps) unless the model spent an extra turn calling `screenshot`.
- **Change (`internal/apps/browser/page.js`, `internal/apps/browser/browser.go`, `internal/plugin/plugin.go`, `internal/desktop/desktop.go`):**
  - `page.js` marks `canvas: true` when any visible `<canvas>` covers at least `240×180` px and 12% of the viewport.
  - Added optional `plugin.Visual` interface (`Visual() bool`), forwarded by `plugin.OfApp` and implemented by `browser.Browser`.
  - `Desktop.Observe` and `Desktop.Look` attach **both** the screenshot and the DOM `[ref]` outline when `Visual()` is true, while still refusing screenshots whenever `Private()` is true.

---

## 3. Drawing Engine & Brush Improvements

- **Brush & colour picker (`internal/draw/brush.go`, `internal/studio/shades.go`):**
  - Fixed hex length validation (`len != 0 && len != 2 && len != 6`), RGB 3-box double-retry and `d.bare` mutation, and empty `probe()` guards.
  - Added `studio.PaintGroup()` to merge coats that snap to the same palette swatch so swatches aren't re-clicked or repainted redundantly.
  - Saved calibrated palette (`d.saved`) across `from:` continuations and reset the brush back to dark (`#111111`) at the end of `paint()`.
  - Widened background border detection (top + left + right) with soft-gradient flood fill (`nearBack <= 0.085`), and removed `math.Sqrt` from `calm()` hot loops.
- **Line tracing & stroke reliability (`internal/draw/draw.go`, `internal/studio/trace.go`, `internal/studio/strokes.go`):**
  - Added `s.URL` fallback in `take()` and improved `onShow` image ranking (`internal/apps/browser/pictures.go`, `internal/studio/tools.go`) for cross-origin full-res images.
  - Cached `Trace()` and prior `part` strokes per `(picture, region, crop)` and updated `pen.Shown()` on a ~50ms cadence.
  - Fixed `thinPen` false positives on `part` calls by probing a single 2-point stroke and skipping redundant re-checks once verified (`d.thinOK`).
  - Made `hatch()` zigzag joins hole-safe (verifying midpoint lies inside `dark`) and widened `Firm()` wiggle to `±0.6` (`1.2px` swing) for 1× displays.

---

## 4. LLM & Desktop Latency Improvements

- **Direct-vision Gemini planner & executor via ACP (`internal/model/agy.go`, `internal/model/cli.go`, `main.go`, `TRADEOFFS.md`):**
  - Replaced the blind `stream-json` + Haiku `WithEyes` planner wrapper with `agy acp --sandbox --include-default-customizations=false`, sending images directly and cancelling via ACP `session/cancel` without killing the warm process.
  - Copilot and `agy` share one ACP client (`internal/model/acp.go`), and `cliMind` plans through any CLI. `gemini-*` models use the same `CLI` as the others, so `gemini-*` models (such as `gemini-4-neon-low`) can also act as the **executor**, calling back into swoop's local token-authenticated HTTP MCP `act` tool while every built-in `agy` tool is refused (`isAct`).
  - Switched `agy` model selection to prefer `session/set_model` when `models` is offered so compound model+tier IDs (`gemini-4-neon-low`) select the exact tier.
- **Faster executor & bounded history (`internal/model/api.go`, `internal/model/mind.go`):**
  - Disabled thinking tokens for Haiku in `apiMind`, added `Rest()` to `apiMind`, and capped `Agent.msgs` at `tooLong` for interactive sessions as well.
- **Reduced desktop settle & IPC overhead (`internal/screen/frame.go`, `internal/desktop/host.go`, `internal/desktop/approve.go`, `internal/ui/ui.go`):**
  - Ignored tiles that still animate after 300 ms in `WaitSettled`, so window transitions are still seen through.
  - Cached active monitor rect in `Pen()` to avoid Hyprland IPC on every stroke/100ms.
  - Short-circuited `Desktop.shell()` on known terminals and remembered a positive `sys.Shell()` for 500ms (never a negative one: a terminal may just have been opened).
  - Guarded `UI.Point` against moving the panel while an approval `Question` is open (`s.ask == (Question{})`).

---

## 5. Models and Turns

### 5.1 One Way to Run Every CLI
- **Problem:** Claude Code, Copilot and `agy` were each started, asked and stopped by code of their own, so every fix had to be made up to three times.
- **Change:** `internal/model/cli.go` has one table of the CLIs, and nothing else asks which of them runs a model. `internal/model/acp.go` is the one client for the Agent Client Protocol; `copilot.go` and `agy.go` hold only what differs. A CLI that ends before it has a session is now an error instead of a hang.

### 5.2 Gemini Did Not See the Screen
- **Problem:** Gemini failed at tasks that needed more than one look. `agy` puts the pictures in a tool's result in a file and tells the model only its name. In two recorded sessions, none of the 45 screenshots taken after an action had reached the model.
- **Change (`acp.go`, `show`):** Each picture goes as a message of its own while the tool `act` is still running. swoop waits until `agy` has ended the message before, which it does after about 30 ms, and then lets the tool return. Without that wait every picture came one step late.

### 5.3 Less for Gemini to Read, and Its Own Coordinates
- **`agy.go`:** swoop writes an agent file (`.agents/agents/swoop.md`) that leaves out `agy`'s own instructions and tools. Its prompt went from about 14,000 to about 430 tokens, before swoop's own.
- **`grid.go`:** Gemini gives places on its own grid from 0 to 1000, and swoop converts them to pixels. Made to give pixels, it thought for seconds or missed.

### 5.4 Long Conversations
- **Problem:** Everything said before is sent again with every turn. For Gemini, 30 old pictures turned a turn of 3 seconds into one of 5.
- **Change:** Above 60,000 tokens (25,000 for Gemini) a second process is started in the background and takes over with the next request that finds it ready (`remember` and `renew` in `claude.go`). Over the API, more than 16 pictures are cut down to the last 4 (`forget` in `api.go`).

### 5.5 Turns That Lead Nowhere
- **The same again:** From the second time on that a kind of action fails or changes nothing in a request, the model is told so, with other ways to try (`trouble` in `prompt.go`).
- **A second look in the same breath:** A call that only looks, within 150 ms of the one before, is answered with one line, as no model can have thought in between (`sameBreath` in `claude.go`).
- **No connection to the browser:** The model is told at the start instead of finding out by trying (`plugin.Stater`).

### 5.6 Waiting for Pages
- **Problem:** After a click on a link, the old page stands still until the new one arrives. swoop took that for a calm screen and sent a picture of the old page. The model then asked to wait. In 113 recorded requests there were 818 such waits, most of them after a click or Return.
- **Change:** `WaitArrived` (`internal/screen/frame.go`) watches the tabs and the address bar, where a browser shows that it is loading. It waits up to 3 seconds if they move, and a quarter of a second if they do not. `plugin.Loader` says in which windows that is worth doing.
- **`wait` means wait:** If it is the first action after a look, it lasts until something changes, or for the whole time. It used to end after 0.7 seconds of calm, and the model took what was slow for broken.

---

## 6. Voice

### 6.1 Combining the Two Recognisers
- **Problem:** The second recogniser always won, but it was often the worse one for ordinary sentences.
- **Change (`choose` in `internal/voice/listen.go`):** The streaming one leads for ordinary requests. The second one leads for commands and code, and where it only adds words that the first lost at the end. The model still gets both versions. A related fix: swoop adds silence to push the last words out of the streaming recogniser. It now does so after 500 ms of quiet instead of 200, because the recogniser misheard the rest of a sentence that went on after that.

### 6.2 Songs
- **Problem:** Words that only the second recogniser heard became requests, and it hears words in any music.
- **Change:** What only the second one hears is ignored.

### 6.3 Letting Gemini Listen
- **Change:** With `hear = true` and a Gemini model as executor, the recording goes along with the transcripts (`internal/loop/sound.go`). swoop then waits 500 ms for the end of a sentence instead of 800, and at most 50 ms for the second recogniser instead of 600. It is off by default, because the recordings go to Google.

---

## 7. Permission

### 7.1 `swoop trust`
- **Change (`internal/gate`):** Turns all questions off and on while swoop runs; `trust = true` starts with it. Everything is still written to `approvals.jsonl`, and the panel says "trusted". There is no shortcut and no spoken form for it, so that a model or a video is not led to use it.

### 7.2 New Folders in VS Code
- **Problem:** The bridge did not run in a folder that the user had not yet trusted, so swoop fell back to the command line to write files. A window without the bridge could also be mistaken for another one that had it.
- **Change:** The bridge works in such folders, and files can be edited there. Running, debugging and testing are refused until the user trusts the folder in VS Code.

---

## 8. What It Came To

### 8.1 Seeing Where Time Goes
Each request in `history.jsonl` now says how long every turn took, what was done, and whether it failed or changed nothing, for every model. `swoop usage` sums up the last 7 days. [How to read it](ARCHITECTURE.md#finding-out-what-is-slow).

### 8.2 Fifteen Everyday Tasks
`TestLiveBench` ran before and after `370ea97`, with one model doing all the work, without planner. Haiku ran each task 3 times and Gemini Helium (`gemini-helium-low`) twice. Seconds, turns and waits are the averages of each task, added up over all 15.

| | Right | Seconds | Turns | `wait` actions |
|---|---|---|---|---|
| Haiku before | 43 of 45 | 199 | 95 | 33 |
| Haiku after | 43 of 45 | 180 | 82 | 13 |
| Helium before | 17 of 30 | 238 | 55 | 4 |
| Helium after | 30 of 30 | 254 | 51 | 2 |

Some of the tasks, before → after:

| Task | Haiku | Helium |
|---|---|---|
| Choose a picture | 24.8 → 11.1 s | 21.5 s, wrong → 10.8 s, right |
| Read far down a page | 8.5 → 3.5 s | 14.3 s, wrong → 7.8 s, right |
| Change one's mind midway | 23.9 → 9.7 s | 15.1 → 22.3 s |
| Slow page | 12.9 → 9.7 s | 18.9 → 14.4 s |
| First links are dead | 12.4 → 22.4 s, one of 3 wrong | 14.2 s, wrong → 31.6 s, right |
| Fill in a form by sight | 8.4 → 12.0 s | 13.3 → 13.6 s |
| Long session | 37.5 → 45.8 s | 70.2 s, wrong → 64.0 s, right |

How to take this:

- **Helium's gain is real.** It was blind before, and wrong attempts often end sooner than right ones, so its total time went up a little.
- **Haiku's gain is mostly fewer waits.** Several tasks became slower. With three runs each, much of the difference for a single task is chance.
- **Not shown:** whether shorter conversations help. The tasks are too short to reach the limit.

### 8.3 Hearing
77 recordings of one person, some of them hard to make out. What was really said was worked out afterwards from the transcripts and the situation, so the percentages are approximate.

| | Wrong words | Entirely right |
|---|---|---|
| Local recognisers, in use at the time | 15.9% | 39 |
| Whisper large-v3-turbo, for comparison | 15.3% | 37 |
| Replayed through swoop on a busy computer, old rule | 23.9% | 31 |
| Replayed in the same way, new rule | 17.0% | 42 |
| Gemini Hydrogen, sound only | 11.0% | 49 |
| Gemini Helium, sound only | 8.0% | 54 |
| Gemini Helium, sound and transcripts | 7.1% | 50 |

Compare the two replays with each other, not with the first line: a busy computer hears worse. The last two lines are too close to tell apart.

### 8.4 Still Open
- Whether Copilot shows its model all pictures from a tool's result has not been checked.
- Sending pictures as messages relies on how `agy` 1.6.4 behaves. `TestShow` checks swoop's side of it, not a new version of `agy`.
- A page that changes itself without the browser showing that it is loading is only watched until it is calm.
- The bar of the browser is taken to be 90 pixels high.

---

## 9. Tests Added & Verification

| Package | New Tests | Coverage |
|---|---|---|
| `internal/screen` | `TestWaitSettledIgnoresAnimation`, `TestDiffInAndTrackAnimated` | Animated-tile exclusion in `WaitSettled`, `DiffIn`, and `TrackAnimated` |
| `internal/loop` | `TestBackoff`, `TestPassiveOngoingEscalatesToPlanner` | `Long` backoff schedule, passive-loop escalation to `Pair` `REVIEW:`, `DONE:` stripping |
| `internal/apps/browser` | `TestPressAndCanvas` | `browser` `press` with `"Enter"` and `"Return"`, `Visual()` `<canvas>` detection |
| `internal/desktop` | `TestVisualReader`, `TestWatchBoundsTargetWindow`, `brush_test.go` | `plugin.Visual` in `Observe`/`Look` (and `Private` override), target-window `Watch` scoping, brush/hex parsing |
| `internal/studio` | `shades_test.go` | `PaintGroup` swatch merging and background flood-fill |
| `internal/model` | `acp_test.go`, `agy_test.go` (`TestAgyActs`, `TestAgyPlans`, `TestAgyLive`, `TestNoSession`) | ACP planner & executor protocol, HTTP MCP `act` calls, permission gating, image payload, and cancellation |
| `internal/model` | `TestShow`, `TestAgyListens`, `TestOffGrid`, `TestForgetsOldPictures`, `TestTakesOver`, `TestTrouble`, `TestSameBreath`, `TestWaited` | Pictures and sound for Gemini, its grid, long conversations, wasted turns, and the time record |
| `internal/screen` | `TestWaitArrived`, `TestWaitSettledSeesTransitionsThrough`, `TestAnimationThatEndsCounts` | Waiting for pages, and what counts as calm |
| `internal/voice` | `TestChoose`, `TestOnlySecondHears` | Which recogniser leads, and ignoring songs |
| `internal/gate`, `internal/desktop` | `TestTrust`, `TestTrusted`, `TestTerminalJustOpened` | Trust, and what is asked before typing in a terminal |
| `internal/apps/code` | `TestWindowInFront` | Which VS Code window is meant |
| `internal/e2e` | `TestWaitsForThePage`, `TestWaitLasts`, `TestTrust`, `TestUntrustedFolder`; with real models `TestLiveHear`, `TestLiveBench` | The whole program |
| `.` | `TestTimeReport` | The time report of `swoop usage` |

`go test ./...` runs all of them except those with real models, which need `SWOOP_LIVE`.
