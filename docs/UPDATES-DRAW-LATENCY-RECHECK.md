# Swoop Updates: Drawing, Latency, Browser Input, and Recheck Loop

Summary of the generic improvements implemented on branch `draw-and-latency` (based on `origin/main` at `acefa96`). All changes are application- and site-agnostic.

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

## 5. Tests Added & Verification

| Package | New Tests | Coverage |
|---|---|---|
| `internal/screen` | `TestWaitSettledIgnoresAnimation`, `TestDiffInAndTrackAnimated` | Animated-tile exclusion in `WaitSettled`, `DiffIn`, and `TrackAnimated` |
| `internal/loop` | `TestBackoff`, `TestPassiveOngoingEscalatesToPlanner` | `Long` backoff schedule, passive-loop escalation to `Pair` `REVIEW:`, `DONE:` stripping |
| `internal/apps/browser` | `TestPressAndCanvas` | `browser` `press` with `"Enter"` and `"Return"`, `Visual()` `<canvas>` detection |
| `internal/desktop` | `TestVisualReader`, `TestWatchBoundsTargetWindow`, `brush_test.go` | `plugin.Visual` in `Observe`/`Look` (and `Private` override), target-window `Watch` scoping, brush/hex parsing |
| `internal/studio` | `shades_test.go` | `PaintGroup` swatch merging and background flood-fill |
| `internal/model` | `acp_test.go`, `agy_test.go` (`TestAgyActs`, `TestAgyPlans`, `TestAgyLive`, `TestNoSession`) | ACP planner & executor protocol, HTTP MCP `act` calls, permission gating, image payload, and cancellation |

All packages (`./internal/plugin`, `./internal/screen`, `./internal/loop`, `./internal/desktop`, `./internal/studio`, `./internal/draw`, `./internal/model`, `./internal/ui`, `./internal/gate`, `./internal/command`, `./internal/apps/browser`, `.`) pass and `./swoop` builds cleanly.
