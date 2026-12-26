#!/bin/bash
# Installs swoop for the current user, or updates it, and walks through its setup:
#   curl -fsSL https://raw.githubusercontent.com/kiranpratyush/swoop/main/install.sh | bash
# Remove it with: rm -rf ~/.local/share/swoop ~/.local/bin/swoop
set -euo pipefail

main() {
  local from="${SWOOP_FROM:-https://github.com/kiranpratyush/swoop/releases/latest/download}" # another place, for tests
  local file=swoop-linux-x86_64.tar.gz
  local app="${XDG_DATA_HOME:-$HOME/.local/share}/swoop/app" bin="$HOME/.local/bin"
  fail() { echo "swoop: $*" >&2; exit 1; }

  [ "$(uname -s)-$(uname -m)" = Linux-x86_64 ] || fail "there is no ready-made build for $(uname -sm); see the README to build it"
  for c in curl tar sha256sum; do command -v $c >/dev/null || fail "please install $c first"; done
  [ "${WAYLAND_DISPLAY:-}" ] || echo "Note: swoop needs Hyprland or another wlroots compositor, and this does not look like one."

  tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
  echo "Downloading swoop..."
  curl -fL --retry 3 --progress-bar -o "$tmp/$file" "$from/$file"
  curl -fsSL --retry 3 -o "$tmp/sums" "$from/SHA256SUMS"
  (cd "$tmp" && grep " $file\$" sums | sha256sum -c --quiet -) || fail "the download is damaged; please try again"
  mkdir -p "$tmp/new" "$(dirname "$app")" "$bin"
  tar xzf "$tmp/$file" --no-same-owner -C "$tmp/new"
  rm -rf "$app"; mv "$tmp/new" "$app"
  ln -sfn "$app/swoop" "$bin/swoop"

  missing=$(ldd "$app/swoop" | awk '/not found/ {print $1}')
  if [ "$missing" ] || ! command -v pactl >/dev/null || ! command -v wtype >/dev/null; then
    echo; echo "swoop also needs a few system packages. Install them with:"
    if command -v pacman >/dev/null; then echo "  sudo pacman -S --needed libxkbcommon libpulse wtype"
    elif command -v apt-get >/dev/null; then echo "  sudo apt install libxkbcommon0 pulseaudio-utils wtype"
    else echo "  libxkbcommon, pactl and wtype, with your package manager"; fi
    [ -z "$missing" ] || fail "then run: $bin/swoop setup"
  fi
  case ":$PATH:" in *":$bin:"*) ;; *) echo "Add $bin to your PATH to start it as swoop." ;; esac

  # The script itself comes in through the pipe, so the questions go to the terminal.
  if (exec </dev/tty) 2>/dev/null; then "$bin/swoop" setup </dev/tty; else "$bin/swoop" setup; fi
}
main # only once all of it has arrived
