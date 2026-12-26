# Postmortem: a deck did not become a company's template

**26 December 2026, on Windows with PowerPoint.** All roles ran on GPT-6.1 Terra through Copilot, with swoop built from `766383d`. Status: fixed on 27 December 2026, tested without PowerPoint; see [What was changed](#what-was-changed).

## In short

A user asked swoop to put a deck it had made into their company's PowerPoint template. After four requests, about 19 minutes and 168 actions, the file contained the template, but 18 of its 19 slides still looked like swoop's.

**Root cause:** swoop's `.pptx` writer puts the design into every single slide: a background, fixed colours and loose text boxes. PowerPoint changes a slide's design through its layout and theme, so a new template has almost nothing to take hold of.

**Why it was not avoided:** `make` cannot take a template, and nothing tells the model so. It was left with converting 18 slides by mouse, and nothing in swoop noticed that this could not work out.

## Impact

- The deck could not be used as a company presentation.
- About 19 minutes, in which the user could not use their computer freely. They took the mouse back twice and stopped swoop once.
- Nothing was lost: the original deck was left alone and the work went into copies.

## What was expected, and what came out

| In the last saved file, of 19 slides | Expected | Found |
|---|---|---|
| Slides with a background of their own, covering the template's | 0 | 18 |
| Slides with an empty text placeholder of the template | 0 | 18 |
| Slides with a fixed colour in the title | 0 | 16 |
| Slides that really look like the template | 19 | 1, the title slide |

The template's master, theme and 73 layouts were all in the file, and every slide was assigned to a layout. That is what makes this failure easy to miss: PowerPoint's layout list says that the template is applied.

17 of the 18 content slides got the same layout, whatever was on them.

## Timeline

Local time. To the user, the four requests from 23:40 on were one job.

| Time | What happened |
|---|---|
| 23:36 | "Create a beautiful PPT." `make` writes 18 slides. This works, in 200 s. |
| 23:40 | "Add animation and a diagram, and use the company's template." swoop finds the template in the browser and downloads it (23:42). After 120 s and 51 actions the user moves the mouse. |
| 23:44 | "Continue." swoop makes a diagram as a separate deck and brings the slides into a copy with the template. |
| 23:49–23:52 | It goes over the slides. About a minute and a half goes on starting and leaving the slide show, whose window lies over the editor. |
| 23:52 | It replies after 534 s and 49 actions, and says honestly that the conversion is incomplete. |
| 23:53 | "Continue further improving." The planner calls the request simple. 122 s and 36 actions go almost wholly into one footer, until the user moves the mouse. |
| 23:57 | "Format the open deck to the company's pattern." 394 s and 32 actions. |
| 23:58 | The file is saved for the last time. |
| 00:03 | The user stops swoop. |

The last request changed 4 slides in small ways, and none of the 18 backgrounds.

## Root cause

### How PowerPoint applies a design

A slide takes its design from three levels:

```mermaid
flowchart TD
  T["Theme<br/>colours and fonts"] --> M["Master<br/>background, logo, text styles"]
  M --> L["Layout<br/>where title, text and pictures go"]
  L --> S["Slide<br/>only the content"]
```

A slide that leaves something out gets it from above. **What a slide says itself wins.** Changing the template replaces the upper three boxes and leaves alone what the slide says itself.

### What swoop writes

swoop says nearly everything in the slide. In `internal/studio/pptx.go`, as of `766383d`:

| Line | What it writes | What it does to a template |
|---|---|---|
| 326 | `<p:bg>` in every slide | covers the template's background and what belongs with it |
| 72, 74 | every colour as `srgbClr`, a fixed value | the theme's colours are never used |
| 224 | only the title as a placeholder | all other text stays in loose boxes, and the layout's text field stays empty |
| 291 | the same layout, "Title only", for every slide | there is no hint which of the template's layouts fits |

Fonts are the exception. They are written as references to the theme (`+mj-lt`, `+mn-lt`), and so they do follow the template. It shows that the same would work for the rest.

This was no slip. swoop designs slides itself and wants them to look the same in every program, and for that, fixed values are the simplest way. That someone would change the template afterwards was not thought of. TRADEOFFS.md did say that templates are not used, but not that a finished deck cannot be moved into one.

### Reproduced without PowerPoint or a model

A new five-slide deck (title, points, steps, diagram, table), straight from `studio.Make`:

| Slide | Own background | Fixed colours | Theme colours | Text boxes | Of these, placeholders |
|---|---|---|---|---|---|
| 1 | yes | 6 | 0 | 2 | 1 |
| 2 | yes | 15 | 0 | 5 | 1 |
| 3 | yes | 17 | 0 | 8 | 1 |
| 4 | yes | 14 | 0 | 5 | 1 |
| 5 | yes | 8 | 0 | 6 | 1 |

So it is not about this deck, this template, the model or PowerPoint: every deck that swoop makes has this problem.

## Five whys

1. **Why did the deck not look like the template?** Its slides kept their own background, colours and text boxes.
2. **Why did they keep them?** PowerPoint leaves alone what a slide says itself, and swoop's slides say everything themselves.
3. **Why was the deck not made with the template to begin with?** `make` takes a colour, a mood and a size. There is no way to give it a template.
4. **Why did swoop try by hand instead of saying so?** The model's instructions describe what `make` can do, and are silent on templates. The limit was only written in TRADEOFFS.md, which the model never sees.
5. **Why did it go on for 19 minutes?** Progress is judged step by step. No step asks whether the way chosen can reach the goal, and no check looks at the file.

## What made it worse

- **The planner repaired steps, not the plan.** It is called when the hands are stuck, and each time it answered with a way around the latest obstacle: leave the slide show, replace the footer. Each answer was sensible, and none questioned the approach.
- **The key finding was noted and not followed.** The notes said that the slides "still need individual master-layout rebuilding". Later requests began with smaller things.
- **"Continue further improving" was taken as simple**, so no plan was made for it. The model saw the footer first and stayed with it.
- **Editing by sight is weak in PowerPoint.** Typed text was added to the footer instead of replacing it, several times, as it was not certain what was selected.
- **The slide show took over the screen.** It was started again and again to check the result, and clicks meant for the editor went to the show.

## What went well

- The template was found and downloaded without help.
- The original deck was never changed.
- swoop did not claim success: it said that the conversion was incomplete.
- Moving the mouse and "stop" worked each time.

## What was changed

All six points are built.

| | Change | Where | What it does |
|---|---|---|---|
| 1 | Tell the model: a deck cannot be put into a template by clicking; say so at once and offer what can be done | `makeHint` in `studio/tools.go` | ends the wasted time, today, in one sentence |
| 2 | Write theme colours (`schemeClr`) where a colour comes from the look, and put the background on the master | `pptx.go` lines 72, 326, 426 | **removes the root cause** for background and colours |
| 3 | Put plain points and text into real placeholders, on a fitting layout | `pptx.go` lines 224, 291, 433 | **removes the root cause** for text |
| 4 | Let `make` take a `template` file: keep its master, theme and layouts, drop its sample slides, fill its placeholders | `make`, `pptx.go` | does what the user asked for, in one step; decks already made can be made again from their stored text |
| 5 | After work on a template, count own backgrounds, fixed colours and empty placeholders in the file | `internal/studio` | notices the failure, whatever caused it |
| 6 | When the planner is called for the second time on one job, ask it whether the way as a whole can work | `internal/loop/pair.go` | helps with every job of this kind, not only slides |

Differences from the plan:

- **1** became the opposite of what was planned: since 4 exists, the hint says that a deck goes into a template in one call of `make`, never by hand.
- **4** also takes decks that swoop did not make. It reads their text, tables and notes, and says how many pictures, charts and drawings it could not take along. Files are found by name, in Documents, Downloads and on the desktop.
- **5** is part of reading a deck: `make` with only a file says how many slides have a background of their own, fixed colours or empty places.

The line numbers above are those of `766383d`. The code is now in `scheme.go`, `template.go` and `office.go`.

The same request, with a small deck and a template made for the test: one call of `make`, 6 seconds with Haiku.

### How to know that it is fixed

A test in `internal/studio`, with a small template made for it, so that no company's file gets into the repository:

- no slide has a `<p:bg>` of its own
- no colour that comes from the look is written as `srgbClr`
- no slide has an empty placeholder
- every slide uses a layout of the template, and different kinds of slide use different ones

These are now tests in `template_test.go`. Microsoft's validator finds no errors in the files, and LibreOffice shows them as meant, also after a change of theme.

Still to do, once and by eye: open a deck in PowerPoint, apply another theme, and see everything change.

## In an older version

Start from the template in PowerPoint: add slides from its layouts, and paste the text without its formatting. Giving `make` the company's main colour gets close in colour, but not in layout, logo or font.

## What this rests on

- swoop's history: requests, times, actions, outcomes
- the text of the Copilot sessions from 23:49 to 23:55. Earlier parts and the last request's session had already been deleted, so for those only the history and the files remain. What swoop saw and thought in the last request is not known.
- the saved files, read as XML. "Looks like the template" was judged from that, not by eye.
- the source code at `766383d`, and the reproduction above
