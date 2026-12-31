# Idea: shortcuts that swoop learns

Some requests need no model: "undo", "volume to forty", "open Spotify". Their list is fixed. This idea is to let it grow by itself: a model does something new, swoop watches, and after a few times it can do it alone, quickly and in the same way each time.

Nothing here is built. The first two steps under [Order of work](#order-of-work) are faults of today and worth mending in any case.

## What there is today

[`habits.go`](../habits.go) is a first version. If a model does the same for the same words twice, swoop repeats it the third time without the acting model. It is careful, and so narrow that it hardly ever helps:

- **The words must be the same**, apart from fillers. In a log of 113 requests, one phrase came more than once. Ten habits were stored, and none had reached the two runs that it needs.
- **At most four steps**, and only of a few kinds. One click in a request, and nothing is learned from it.
- **Success is not checked.** If no step returns an error, the panel shows "✓".
- **The model is not told** what was already done when a habit breaks off. It gets the request as if nothing had happened, and may do a step twice.

## What can become a shortcut

What counts is not how long the work is, but whether the steps stay the same.

| | Example | |
| --- | --- | --- |
| Same meaning, other words | "open my mail", "bring up email" | Yes |
| One pattern with a gap | "play *jazz* on Spotify", "play *rock* on Spotify" | Yes, and probably the greatest gain |
| A longer routine | "start my work setup": three programs, each in its place | Yes, if each step can be checked |
| Something that needs judgement | "reply to the important mails" | No. The right steps differ each time |

## What a step looks like

A step does not hold a place on the screen. It holds *what* is meant, and swoop looks for it anew each time:

```
window:  Spotify
target:  search box, named "What do you want to play?"
action:  click
expect:  the cursor is in that box
```

### Finding the target again

Windows move, change size and sit on another screen. So, the best way first:

| Way | Example | When the window has moved |
| --- | --- | --- |
| 1. No click at all | open an address, press Ctrl+L, tell the media player to pause | does not matter |
| 2. Ask the program by name | "the button called Search": it says where that is *now* | works |
| 3. Look for it in the picture | the same icon or text, within that window | mostly works. Themes, sizes and things that look alike mislead it |
| 4. Ask a model for this one thing | "where is the search box?" | works, for about one turn instead of several |
| 5. A fixed place | (812, 340) | breaks. **Never store this** |

No match, or two of them, means that swoop does not know. Then it hands over.

What each kind of program allows:

- **Web pages** list their fields and buttons by name already, so they are the place to begin. A number from that list must not be stored, as it holds only for that one look: store the name and the kind.
- **VS Code** takes commands, so nothing has to be clicked.
- **Other programs** are only a picture to swoop. They need [Read native programs](ROADMAP.md#5-read-native-programs) first, and some will say too little even then.

## How swoop notices that something is wrong

It does not have to understand what went wrong. It only has to see that something it expected did not come. Every step is checked three times:

| When | Question | "play jazz on Spotify" |
| --- | --- | --- |
| Before | Is what I need there? | Is Spotify open and in front? Is there one search box? |
| After | Did it happen, in time? | Does the box say "jazz"? |
| At the end | Is the goal reached? | Does the system say that Spotify is playing? |

**Go on only with proof. "Not sure" counts as "no".** Handing over for nothing costs a few seconds. A mistake that nobody notices can cost much more.

**Where the checks come from.** While a model does the work, swoop notes what is true after each step: the window in front, its title, the text in a field, what is playing. What was the same in every run becomes the check. What differed, such as the time or a song's name, is left out.

**What counts as proof**, the best first:

1. What the system says: windows, volume, what is playing.
2. What the program says: address, text in a field, names of buttons.
3. The picture. It only shows that *something* changed, not that it was the right thing.

If a step has only the third kind, the request does not become a shortcut.

## Handing over

The model takes over in the middle, so it has to know where the middle is:

> The user asked: play jazz on Spotify. Already done: opened Spotify, clicked the search box. Failed: expected "jazz" in the search box, but it is empty. This is the screen now. Do not repeat what is done; carry on from here.

A step that was begun, and of which nobody knows whether it worked, is named as such. The model looks before it does it again. It is the same question as in [Jobs that survive a restart](ROADMAP.md#4-jobs-that-survive-a-restart).

## How one is learned

1. A model does the work, and swoop notes steps, targets and what was true after each.
2. After some runs with the same steps, swoop compares them. What differs and also stands in the request is the gap: *jazz*, *rock*.
3. swoop asks: "Shall I remember 'play … on Spotify'?" Nothing with a gap is used before you agree.
4. From then on it runs alone, with all checks.
5. It is dropped if you say "no" or "wrong" right after it, or if it fails twice in a row.

You can see, change and delete all of them in a file that can be read.

## What can go wrong

| Danger | What to do |
| --- | --- |
| **Close in words, opposite in meaning.** "Don't open Spotify" is almost "open Spotify" | Begin with patterns and not with likeness. Any word left over that the pattern does not explain: ask a model |
| **The wrong thing, done well.** You said "Jaz", the artist, and it plays jazz. Every check is passed | Only you can notice. Show what was understood: "Playing jazz". Your "no" counts against the shortcut |
| **What cannot be taken back.** The mistake is seen after the mail has gone | Sending, buying and deleting ask you *before* the step, every time, or are not learned at all |
| **The program was changed** | The checks fail, the model takes over, and after two times the shortcut is dropped |
| **What goes into the gap is private or hostile** | Never learn from password fields. Put the words in as text only, never as part of a command |
| **You use the computer meanwhile** | As always: moving the mouse stops it, and nothing is held down afterwards |

## Order of work

Each step is of use without the next.

1. **Say what was done.** When a habit breaks off, tell the model which steps were carried out and which one failed.
2. **An honest "✓".** Show it only if there is proof of the result.
3. **Count.** Go through some weeks of requests by hand, and group them by pattern. If fewer than about one in ten fits any, stop here.
4. **Gaps, without clicks:** programs, addresses, media, windows.
5. **Web pages**, with targets by name.
6. **Other words for the same**, with a small model on this computer. It only suggests: the pattern and the checks still decide.
7. **Native programs**, once they can be read.

## How we would know that it helps

- **Reach:** the share of requests done without the acting model.
- **Wrong runs:** how often a shortcut ran that was not meant. The aim is none, and this comes before all else. Test it with sentences that are close and mean something different.
- **Handed over:** how often, and whether the model then finished without doing anything twice. Plant faults for this: a closed window, a renamed button, two that look alike, a page that does not load.
- **Time:** against the same request done by a model.

Models that become much faster make the time saved smaller. What stays is that a shortcut costs nothing, works offline and does the same thing every time. See [The longer road](ROADMAP-LONG.md).
