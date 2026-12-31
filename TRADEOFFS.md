# Trade-offs

What swoop gives up for being small and fast, and what does not work yet.

## Speed before certainty

- Actions run while the model is still writing its answer. That saves seconds, but an answer that is cut off may already have acted.
- The fast model starts at once and the planner thinks alongside, so a hint can come after the first click.
- For a request whose outcome is plain, the model gives its reply along with the actions, and you see it as soon as they are through and the screen has changed. It has not looked at the result then. Whatever the planner is in on is still checked.
- What you say over work in progress reaches the model with its next look, usually within a few seconds. Only words that may call it off ("no", "wait", "don't", "close") break it off at once, and those are known in English only.
- A program connected over MCP is explained to the model only when it is needed. That keeps long conversations short, but the first use can take a turn more.
- Asking before sending, buying or deleting is an instruction to the model, not a lock.
- Simple commands are recognised without a model. That covers common English phrases only; anything else goes to a model and takes a second or more.

## Working side by side

- You share one pointer and one keyboard. While you type without a pause swoop waits, and gives up on an action after 45 seconds. Only pages and VS Code, where it needs neither, go on meanwhile.
- If you start to type in the very moment that swoop acts, a few characters can land in its window, or up to 24 of its own in yours.
- A window that opens within 8 seconds of swoop launching something is taken for swoop's and moved to its screen.
- It needs Windows or Hyprland, and a compositor that says when you are idle. Programs that keep to a single window, such as Spotify, stay on your screen if you have them open there.

## Hearing and obeying

- English only. The microphone is open while swoop runs, so use `swoop mute` around other conversations.
- Speech is recognised on your computer, and not perfectly: on 77 recordings of one person, about one word in six was wrong. The model gets both recognisers' versions and mostly works out what was meant. With `hear = true` Gemini listens itself, which more than halves that, but sends your recordings to Google.
- What only the second recogniser hears is ignored, or songs would become requests. Now and then that loses something said very softly.
- A lone "stop" is caught about 9 times in 10, "okay, stop" 12 in 12. For certainty, move the mouse.
- It does not always do as told: in our 36 text-only trials with many conditions, Haiku met all of them in 34 to 36, depending on the version.

## Sight

- Outside VS Code and the browser it goes by sight, and in turns, so it cannot follow moving targets.
- Whether a page is loading is seen by the browser's bar. A page that changes itself without the browser showing it, as many web apps do, is only watched until it is calm, so a slow one may still be looked at too early.
- Passwords and card numbers in web forms are recognised by the field's type and name, so an oddly named field can slip through. This needs the browser connection.

## Slides and drawings

- Slides are laid out for you: you choose design, colour, mood and size, not the place of each thing. With `template` they take a PowerPoint template's design instead.
- A template's title slide shows a picture only if the template has a place for one. The preview the model sees is simplified, and measures exactly only if the template's fonts are installed. When a finished deck is put into a template, its text, tables and notes come along; its pictures, charts and drawings do not, and swoop says how many are missing. This was tested with Microsoft's file validator and LibreOffice, not yet with PowerPoint itself.
- Charts in a presentation are shapes. You can recolour and move them, but there is no data sheet behind them.
- Each design asks for fonts that Windows has. Where one is missing, a similar one takes its place, and lines may break differently.
- Pictures on slides are free ones, so there are few of products and living people. For those, or to draw one, swoop looks in the browser; taking a picture from a page needs the browser connection, else it is saved as a file. Check the licence before you publish.
- A photo is drawn well if its subject stands before a calm background. Among leaves, grass or a crowd, lines of the background get in.
- What an open file shows does not change under you: programs lock or keep what they have open, so a later change becomes a new file with a number.
- Drawing takes the mouse, up to about 22 seconds for a photo, and up to 16 more for the places it looks closer at. It draws contours with the pen that is chosen, and hatches what is black; only the places it looks closer at get a second, lighter shade. In colour it takes up to 30 seconds more for each of up to eleven colours, mostly about 5 to 15, which are flat, and what is smaller than the pen gets none. The model says what matters in a picture and where, so a place it misses stays plain. Fine texture, such as fur or cracks in an old painting, can leave a few stray marks. Some programs, whiteboards above all, smooth what is drawn by hand; swoop slows down before corners to keep them, which leaves time for fewer lines, but the smallest marks still get rounder there than in Paint. A blurred background is left out, a sharp and busy one is drawn as well.

## Models

- **agy** plans and acts over ACP with direct screenshot vision (calling only swoop's local HTTP MCP `act` tool when acting). Your screenshots, the screen's text, and your recent requests go to Google, and `agy` keeps its conversations under `~/.gemini`. It runs sandboxed in an empty folder with all non-swoop tool permissions rejected. It does not pass on pictures that a tool returns, so swoop sends them as messages of their own while the tool runs. That was found by trying, with version 1.6.4, and another version may behave differently.
- **Copilot** gets only swoop's own tools. Whether it shows the model all pictures that they return has not been checked. In three live trials two went well, and one was refused by Copilot's service. It works at the least reasoning effort that the model offers; with plain `copilot` it chooses both itself, so naming a model is faster. Without the GitHub CLI's sign-in its record of a session, pictures included, lands in `~/.copilot/session-state`: swoop deletes its own when it ends, but not if it is killed, and the text stays in Copilot's `session-store.db`.
- **DeepSeek and OpenRouter** are only tested against a fake server so far.

## Linux

- Hyprland is what it is built for. Other wlroots compositors such as sway show and control the screen, but not windows and workspaces. GNOME, KDE and X11 do not work.
- Rotated and 10-bit outputs are unsupported.

## Windows

- Tested on GitHub's Windows machine, not yet in daily use.
- It cannot tell a laptop's own screen from others, go to a desktop by number or see what is playing.
- Windows does not let it touch programs that run as administrator.
- The program is not signed, so SmartScreen asks first.
