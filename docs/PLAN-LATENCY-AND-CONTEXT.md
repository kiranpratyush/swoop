# Proposal: Making swoop Faster, Snappier, and Better at Long Conversations

This document explains—in plain English—every improvement we plan to make to **context management** (how swoop remembers things over long sessions) and **latency & fluidity** (how fast and smooth swoop feels).

Nothing in the code has been changed yet. Read through each item, see what it does and what trade-offs it has, and tell me which ones you want to build, tweak, or skip.

---

## The Big Picture

Every request in swoop goes through a short chain:

```mermaid
flowchart LR
  A["1. You speak<br/>(voice pause)"] --> B["2. Look at screen<br/>(capture + encode)"]
  B --> C["3. Ask the model<br/>(tokens in → stream out)"]
  C --> D["4. Act & wait<br/>(click / type / settle)"]
  D --> E["5. Update panel<br/>(text + gliding cursor)"]
```

- **Context improvements** shrink box **3** and keep the model from forgetting important things during long sessions.
- **Latency & fluidity improvements** trim wasted milliseconds out of boxes **1, 2, 4, and 5** so the whole experience feels instant and smooth.

---

## Part 1: Better Context for Larger Conversations

When you talk to swoop for 15–30 minutes, every new turn sends the whole conversation again—screenshots, page outlines, and earlier messages. Here are the 5 gaps we found and how to fix them.

### C1. Clean up *all* old screenshots and huge text dumps (API mode)

- **What happens today:** Over the direct API ([`internal/model/api.go`](../internal/model/api.go)), swoop already deletes old screenshots once there are more than 16, keeping the last 4. However:
  1. It only looks inside *tool results* and misses the initial screenshot attached at the start of every new request. Twenty short requests leave 20 screenshots sitting in memory.
  2. It never trims huge *text* snapshots (like 9 KB browser outlines or full VS Code files).
  3. The API planner ([`internal/model/mind.go`](../internal/model/mind.go)) never trims old screenshots at all.
- **What we'll change:**
  - Let `forget()` scan **both** initial user screenshots and tool-result screenshots (still dropping in batches of `16 → 4` so prompt caching keeps working).
  - Also collapse old huge text snapshots (`> 2,500` characters) once more than 12 pile up, keeping the newest 3 in full and leaving a 1-line note for older ones.
  - Add batch screenshot cleanup (`8 → 2`) to `apiMind`.
- **Trade-off / safety:** Low risk. We still keep the most recent images and text in full, and batch dropping preserves cache hits.

---

### C2. Fix planner resets, remove planner startup stalls, and reset the Senior model

- **What happens today:**
  1. In [`internal/model/mind.go`](../internal/model/mind.go), the planner and triage models always wait until **60,000 tokens** to reset—they ignore Gemini's faster **25,000-token** limit and ignore your `-context` setting.
  2. When a CLI planner resets (`cliMind.Rest()`), it kills the old process and starts a new one on the spot. If you speak right away, the planner has to wait ~3 seconds to boot up. (The main executor already avoids this by pre-warming a `spare` process in the background!)
  3. In [`internal/loop/pair.go`](../internal/loop/pair.go), the Senior model (`p.expert`, e.g., Opus) is never told to `Rest()`, so its conversation grows forever.
  4. When a planner resets, it only saves the *first line* of each old prompt—which for `REVIEW:` or `STUCK:` is just `"REVIEW: the hands say: …"`, losing what the user actually asked for.
- **What we'll change:**
  - Respect `-context` and Gemini's 25,000-token limit in `Mind`.
  - Give `cliMind` the same background `spare` process swap that the executor uses (zero boot wait).
  - Call `Rest()` on `p.expert` too.
  - Keep the user's goal in the planner's short reset summary instead of only the raw first line.
- **Trade-off / safety:** Low risk; reuses the exact warm-swap design already tested in `claude.go`.

---

### C3. Stop long background jobs from crowding out your conversation memory

- **What happens today:** When swoop runs an hours-long job (`ONGOING 60: waiting for the build`), every wake-up calls `remember()` and pushes a `"Still on the same job…"` entry into the 12-item memory list (`recent`). After 12 wake-ups, all your earlier normal requests are pushed out. Also, in CLI mode ([`internal/model/claude.go`](../internal/model/claude.go)), a reset still prepends `<earlier>` even when the new message is already a self-contained `Resumed` job summary (duplicating text).
- **What we'll change:**
  - Skip `<earlier>` when a task starts with `Resumed` (matching `api.go`).
  - Don't record intermediate `ONGOING` / `Resumed` wake-ups in the 12-item `recent` list—only record normal requests and the final outcome.
- **Trade-off / safety:** Very low risk; strictly cleaner memory.

---

### C4. Remember lasting user rules across resets, and stop re-sending unchanged screen info

- **What happens today:**
  1. The system prompt promises the model will remember lasting preferences (*"from now on"*, *"always"*, *"never"*). But when a conversation resets, swoop only carries over the last 12 requests—so a preference you set 15 requests ago silently disappears.
  2. At the start of every request, [`Desktop.Enter()`](../internal/desktop/desktop.go) clears `d.told = nil`. That forces swoop to re-send the full window list, volume/media state, and identical 9 KB browser/VS Code text even if nothing changed since your last sentence a few seconds ago.
- **What we'll change:**
  - **Pinned preferences:** Keep a tiny separate list (up to 6 items) of requests containing lasting-rule cues (`"from now on"`, `"always"`, `"never"`, `"remember to"`) and carry them across *every* reset until cleared.
  - **Keep `Told` until reset:** Only reset `d.told` when the model's conversation actually resets (not on every new request). Because `Told.News()` already compares every section against last time, anything that changed is still sent in full, while unchanged sections are skipped.
- **Trade-off / safety:** Medium-low risk. We'll make sure `d.told` *always* resets whenever a new process or cleared message list starts, so a fresh model never misses the screen state.

---

### C5. Hand off cleanly in the middle of a huge single task (20–40 turns)

- **What happens today:** A CLI conversation only swaps to its fresh `spare` process *between* requests. If one giant task takes 30–40 turns (especially on Gemini), the conversation can blow well past 25k–60k tokens mid-task and get slower and slower until the task finishes.
- **What we'll change:** Inside [`CLI.act()`](../internal/model/claude.go), if a single task has already run ≥ 12 turns, exceeded its token limit, *and* the `spare` process is already warm and ready, swoop triggers a clean stretch checkpoint (`loop.ErrTurns`). `loop.Long` already knows how to catch that, summarize progress, and immediately continue the job on the fresh `spare` process.
- **Trade-off / safety:** Medium risk—worth checking carefully so it never interrupts a task that was about to finish on the next turn. (Easy to make conservative, e.g., only after turn 12+ and when clearly over budget.)

---

## Part 2: Lower Latency & Snappier Feel

Here is where you *feel* swoop hesitate today—and the 7 changes that remove those pauses.

### L1. Make the side panel and gliding pointer feel silky smooth

- **What happens today:** In [`internal/ui/ui.go`](../internal/ui/ui.go), one single loop draws the panel *and* runs animations using `time.Sleep`:
  - Edge glow on start sleeps **50 ms**.
  - Cursor glide sleeps up to **240 ms**.
  - Click animation sleeps **~100 ms**.
  While it sleeps, **no panel text update** (`Hearing`, `Doing`, `Idle` reply, or approval prompt) can paint, and rapid clicks queue up behind the first glide.
- **What we'll change:** Separate pointer/glow animations from panel redraws (and let a new pointer target smoothly interrupt an unfinished glide).
- **Expected feel:** Panel text, replies, and buttons update **instantly**, and the pointer never lags behind fast clicks.
- **Trade-off / safety:** Low risk; purely visual code in `internal/ui`, and we'll add a unit test verifying panel updates never block on pointer glides.

---

### L2. Remove "dead air" while the model starts thinking

- **What happens today:** As soon as you finish speaking, the panel shows your words with an empty status line for 1–3 seconds until the first action executes (or 2 seconds if a long action is streaming).
- **What we'll change:** Show crisp micro-status steps right away (`"looking…"` while capturing the screen → `"thinking…"` once sent to the model → the live action name as soon as the first action begins).
- **Expected feel:** Even when the model takes 1.5 seconds, swoop feels alive from the very first millisecond.
- **Trade-off / safety:** Very low risk.

---

### L3. Cut 400–560 ms off voice commands like "open Spotify" or "close Chrome"

- **What happens today:** After you stop speaking, [`voice/listen.go`](../internal/voice/listen.go) waits:
  - **240 ms** if it recognizes a complete built-in command (`"undo"`, `"scroll down"`).
  - **800 ms** (`patience`) for everything else—*including* instant local commands like `"open Spotify"`, `"close Firefox"`, `"go to github.com"`, `"work on the other screen"`, and learned habits!
  Why? Because `Whole` and `Ready` in [`main.go`](../main.go) only check `grammar.Match` and VS Code dictation.
- **What we'll change:** Teach `Whole` / `Ready` to also recognize `app`, `arrange`, `visit`, `cowork`, and learned `habits`.
- **Expected gain:** **400–560 ms faster** on every app launch, window move/close, site open, and learned habit.
- **Trade-off / safety:** Low risk—we only treat a phrase as `Whole` when it already matches a real open window, known app, site, or habit, so half-finished sentences like `"open Spotify and play…"` only match when complete or wait a tiny bit if ambiguous.

---

### L4. Parallel screen capture + speculative pre-capture while you pause speaking

- **What happens today:**
  1. When `Desktop.Observe()` ([`internal/desktop/desktop.go`](../internal/desktop/desktop.go)) runs, it captures/encodes the screen, *then* fetches system info (volume/media), *then* fetches the window list—one after another.
  2. During the 400–800 ms silence while swoop waits to make sure you finished speaking, swoop does no screen capture at all.
- **What we'll change:**
  1. Run `Grab()+Encode()`, `d.system()`, and `d.windows()` **in parallel** on every turn.
  2. About 200 ms into your end-of-speech pause (right when the second speech model starts), speculatively capture the screen/page in the background. When your sentence finishes a moment later, if the screen hasn't changed, the initial observation is already ready in **~0 ms**.
- **Expected gain:** Saves **20–80 ms** on every turn and **50–150 ms** on the first turn of voice requests.
- **Trade-off / safety:** Medium-low risk; speculative capture has a short freshness window (~1 s) and is immediately discarded if the focused window or screen changed before sending.

---

### L5. Don't re-encode or re-send the exact same screenshot when nothing changed

- **What happens today:** If the model clicks a dead area and nothing on the screen changed (`o.Changed == false`), swoop still JPEG-encodes the exact same frame and sends ~1,200–1,600 duplicate vision tokens to the model.
- **What we'll change:** When `acted == true`, `look == false`, `o.Changed == false`, and the model already saw this exact frame on the previous turn, skip JPEG encoding and tell the model: *"Nothing visibly changed (the screen is identical to the last screenshot)."* (If the model explicitly calls `screenshot`, we still always send the picture.)
- **Expected gain:** Saves encode time + noticeable model prefill time and tokens on every no-op turn.
- **Trade-off / safety:** Low risk; models already get `"Nothing visibly changed."` today, and explicit `screenshot` calls still force a fresh image.

---

### L6. Faster browser page waiting (`WaitArrived`) with 3× less CPU work

- **What happens today:** In [`internal/screen/frame.go`](../internal/screen/frame.go) and [`internal/desktop/desktop.go`](../internal/desktop/desktop.go):
  1. `WaitArrived` captures frames until the page loads, then **throws away** the final frame—so `Observe()` immediately captures the screen *again*.
  2. Every 15 ms tick inside `WaitArrived` scans the entire 8 MB screenshot **3 separate times** (`TrackAnimated`, `DiffIn`, `Diff`).
- **What we'll change:**
  - Return the already-captured settled `*Frame` from `WaitArrived` so `Observe()` reuses it with 0 extra captures.
  - Combine the animation tracking and diff into a **single pass**, and stop comparing against `before` once the new page has already appeared (`there == true`).
- **Expected gain:** Eliminates 1 full screen capture per browser navigation and cuts CPU usage ~3× during page loads, without breaking any timing bounds in `TestWaitArrived`.
- **Trade-off / safety:** Very low risk; purely internal optimization with existing tests verifying exact timing behavior.

---

### L7. Much faster typing on Linux (clipboard paste + fewer pauses)

- **What happens today:**
  - On Windows, swoop pastes long lines (60+ characters) using the clipboard and restores your old clipboard afterwards (`platform.Lender`). On Linux, `Lender` isn't implemented yet, so every character is typed one by one.
  - Even though Linux Wayland types at 1 ms/character, [`Desktop.typeOut()`](../internal/desktop/share.go) still pauses for a `50–200 ms` screen-settle check after **every 24 characters**—even when you aren't co-working on two screens.
- **What we'll change:**
  - Implement `platform.Lender` on Linux using `wl-paste` / `wl-copy` (refusing non-text clipboards like images so your clipboard is never damaged, matching Windows).
  - When not co-working (`!d.apart()`), avoid unnecessary intermediate 24-char settle pauses while keeping the initial field-open wait and final settle check (so slow-opening fields and `TestTypesWhenReady` keep working 100%).
- **Expected gain:** Typing a sentence or paragraph on Linux drops from ~400–800 ms to **~50–100 ms**.
- **Trade-off / safety:** Low risk; `paste()` already detects if a program ignores `Ctrl+V` and automatically falls back to typing (and never pastes into terminals).

---

## One Thing We Intentionally Left Out (For Now)

- **Skipping `Triage` on short "hard" questions (like *"which train is best"*):** Existing test [`TestTriage`](../internal/loop/triage_test.go) explicitly enforces the design rule *"whether a request is hard is for triage to say."* Rather than breaking that contract, we keep `Triage` in place and speed up the planner side via **C2** (background warm-swap so the planner never stalls on startup).

---

## Review Checklist — Tell Me What You Want to Build

| ID | Summary | Risk | Build? |
| --- | --- | --- | --- |
| **C1** | Prune user-turn images, large text dumps (API), and `apiMind` images | Low | `[ ]` |
| **C2** | Respect `-context` & 25k Gemini limit in `Mind`, warm-swap `cliMind`, rest `p.expert` | Low | `[ ]` |
| **C3** | Stop `ONGOING`/`Resumed` stretches from polluting `recent` or duplicating `<earlier>` | Very low | `[ ]` |
| **C4** | Pin lasting preferences across resets + keep `Told` until conversation resets | Low-Med | `[ ]` |
| **C5** | Mid-task handoff to warm `spare` on 12+ turn over-budget CLI runs | Medium | `[ ]` |
| **L1** | Decouple UI panel redraws from pointer glide / glow sleeps | Low | `[ ]` |
| **L2** | Show live micro-status (`looking…` / `thinking…`) during model TTFT | Very low | `[ ]` |
| **L3** | Add `app`, `arrange`, `visit`, `cowork`, `habits` to fast voice `Whole`/`Ready` | Low | `[ ]` |
| **L4** | Parallelize `Observe()` + speculative screen pre-capture on voice pause | Low-Med | `[ ]` |
| **L5** | Skip duplicate JPEG encode/upload when `o.Changed == false` | Low | `[ ]` |
| **L6** | Return settled frame + fuse 3× scans in `WaitArrived` | Very low | `[ ]` |
| **L7** | Add Linux Wayland clipboard `Lender` + reduce mid-string typing pauses | Low | `[ ]` |

> **Before we implement:** Note that `go` wasn't found in the default `PATH` of this terminal session. If Go is installed in a custom path on your machine, let me know where it is (or we can check before running `go test ./...`).
