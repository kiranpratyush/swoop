# Observation: a deck did not become a company's template

Seen on 26 December 2026, on Windows with PowerPoint, with GPT-6.1 Terra through Copilot for every role. Taken from swoop's history, what was left of the Copilot sessions, and the saved files. The session of the last request was already deleted, so for that one there are only the history and the file.

## What was asked

An 18-slide deck, made by `make`, was to get a diagram and animations and be put into the company's PowerPoint template. swoop found the template in the browser and downloaded it.

| Request | Time | Actions | How it ended |
|---|---|---|---|
| Add animation and a diagram, use the company template | 120 s | 51 | the user moved the mouse |
| "continue" | 534 s | 49 | swoop said that the conversion was incomplete |
| "continue further improving" | 122 s | 36 | the user moved the mouse |
| Format the open deck to the company's pattern | 394 s | 32 | stopped |

Together about 19 minutes and 168 actions.

## What came out

The file has the template's master, theme and 73 layouts, and every slide is assigned to one of them. It still does not look like the template:

| In the last file, of 19 slides | Slides |
|---|---|
| Really built with the template (the title slide) | 1 |
| With swoop's own background, which covers the template's | 18 |
| With an empty text placeholder of the template, beside the old text boxes | 18 |
| With a fixed colour in the title | 16 |

17 of the 18 use the same layout, whatever is on them. The last request changed 4 slides in small ways and none of the backgrounds.

## Why

1. **`make` cannot use a template.** It always writes its own master, theme and two layouts (`internal/studio/pptx.go`). Its `look` takes a colour, a mood and a size, not a file. So the model had to convert the deck by hand.
2. **What `make` writes does not take on another template.** Every slide has its own background and fixed RGB colours. Only the title is a placeholder; all other text is in loose boxes. PowerPoint changes what comes from the theme or sits in a placeholder, and there was next to nothing of that. The fonts do follow, as they refer to the theme.
3. **By hand it is too much.** Each of 18 slides needs its background removed, its text moved into placeholders and its colours changed, all by sight and mouse. Nothing in the tools does this for a whole deck.
4. **The time went elsewhere.** In "continue", about a minute and a half went on starting and leaving the slide show, whose window lay over the editor. "Continue further improving" was spent almost wholly on one footer: typing added to the old text instead of replacing it.
5. **Nothing checked the result against the request.** The planner noticed each small failure, but kept to repairs of single slides. It never said that the way itself could not work. The notes did say that the slides "still need individual master-layout rebuilding", and no later request got to it.

## What would help

Not built yet, most useful first:

1. **A template for `make`**: a `template` file (`.pptx` or `.potx`) whose master, theme and layouts are kept, and whose sample slides are dropped. Titles, points and pictures go into its placeholders, with the layout chosen by what a slide holds. Decks that swoop made can then be made again from their stored text, in one step.
2. **Theme colours in the `.pptx` writer**: `schemeClr` in place of `srgbClr` where a colour comes from the look, and the background on the master instead of on every slide. Then changing the design in PowerPoint works too, also without 1.
3. **Real placeholders for text**, at least for plain points.
4. **A check at the end**: count the slides with a background of their own, fixed colours or empty placeholders, and say so.
5. **A hint for the model**: do not restyle a whole deck by clicking. Say early that it cannot be done, and offer what can.

A test for 1 and 2: make a deck with a small template made for the test, and require that no slide has its own `<p:bg>`, that no placeholder is empty, and that every slide uses a layout of the template.

## Until then

Start from the template in PowerPoint: new slides from its layouts, then paste the text without its formatting. Giving `make` the company's main colour comes close in colour, but not in layout, logo or font.
