# Trade-offs

What swoop gives up for being small and fast, and what does not work yet.

## Speed before certainty

- Actions run while the model is still writing its answer. That saves seconds, but an answer that is cut off may already have acted.
- The fast model starts at once and the planner thinks alongside, so a hint can come after the first click.
- For a request whose outcome is plain, the model gives its reply along with the actions, and you see it as soon as they are through and the screen has changed. It has not looked at the result then. Whatever the planner is in on is still checked.
- What you say over work in progress reaches the model with its next look, usually within a few seconds. Only words that may call it off ("no", "wait", "don't", "close") break it off at once, and like speech itself they are English only. What you type always does, in any language.
- Asking before sending, buying or deleting is an instruction to the model, not a lock.
- Simple commands are recognised without a model. That covers common English phrases only; anything else goes to a model and takes a second or more.

## Working side by side

- You share one pointer and one keyboard. While you type without a pause swoop waits, and gives up on an action after 45 seconds. Only pages and VS Code, where it needs neither, go on meanwhile.
- If you start to type in the very moment that swoop acts, a few characters can land in its window, or up to 24 of its own in yours.
- A window that opens within 8 seconds of swoop launching something is taken for swoop's and moved to its screen.
- It needs Windows or Hyprland, and a compositor that says when you are idle. Programs that keep to a single window, such as Spotify, stay on your screen if you have them open there.

## Hearing and obeying

- English only. The microphone is open while swoop runs, so use `swoop mute` around other conversations.
- A lone "stop" is caught about 9 times in 10, "okay, stop" 12 in 12. For certainty, move the mouse.
- It does not always do as told: in our 36 text-only trials with many conditions, Haiku met all of them in 34 to 36, depending on the version.

## Sight

- Outside VS Code and the browser it goes by sight, and in turns, so it cannot follow moving targets.
- Passwords and card numbers in web forms are recognised by the field's type and name, so an oddly named field can slip through. This needs the browser connection.

## Models

- **agy** plans, but cannot act. It cannot see either, so Haiku describes the screen to it in words. In our tests it was as accurate as Sonnet, but slower. The screen's text and your recent requests go to Google, and `agy` keeps its conversations under `~/.gemini`. It runs in an empty folder with its commands, files, web and browser denied.
- **Copilot** gets only swoop's own tools. In three live trials two went well, and one was refused by Copilot's service. It works at the least reasoning effort that the model offers; with plain `copilot` it chooses both itself, so naming a model is faster. Without the GitHub CLI's sign-in its record of a session, pictures included, lands in `~/.copilot/session-state`: swoop deletes its own when it ends, but not if it is killed, and the text stays in Copilot's `session-store.db`.
- **DeepSeek and OpenRouter** are only tested against a fake server so far.

## Linux

- Hyprland is what it is built for. Other wlroots compositors such as sway show and control the screen, but not windows and workspaces. GNOME, KDE and X11 do not work.
- Rotated and 10-bit outputs are unsupported.

## Windows

- Tested on GitHub's Windows machine, not yet in daily use.
- It cannot tell a laptop's own screen from others, go to a desktop by number or see what is playing.
- Windows does not let it touch programs that run as administrator.
- The program is not signed, so SmartScreen asks first.
