#!/bin/bash
# Installs swoop for the current user, or updates it, with an icon among your apps, and
# walks through its setup:
#   curl -fsSL https://raw.githubusercontent.com/kiranpratyush/swoop/main/install.sh | bash
# That takes the latest release. Started from a copy of the repository, it builds that:
#   git clone https://github.com/kiranpratyush/swoop && swoop/install.sh
# Remove it with: install.sh --remove (your settings and the speech models stay)
set -euo pipefail

main() {
  local from="${SWOOP_FROM:-https://github.com/kiranpratyush/swoop/releases/latest/download}" # another place, for tests
  local raw=https://raw.githubusercontent.com/kiranpratyush/swoop/main/desktop
  local file=swoop-linux-x86_64.tar.gz
  local data="${XDG_DATA_HOME:-$HOME/.local/share}" bin="$HOME/.local/bin"
  local app="$data/swoop/app" entry="$data/applications/swoop.desktop" icon="$data/icons/hicolor/scalable/apps/swoop.svg"
  local source=""
  fail() { echo "swoop: $*" >&2; exit 1; }

  case "${1:-}" in
    "") ;;
    --remove)
      rm -rf "$app" "$bin/swoop" "$entry" "$icon"
      refresh
      echo "swoop is removed. Your settings and the speech models are still in ${XDG_CONFIG_HOME:-$HOME/.config}/swoop and $data/swoop."
      return ;;
    *) fail "$1 is not known; there is only --remove" ;;
  esac

  [ "$(uname -s)-$(uname -m)" = Linux-x86_64 ] || fail "it runs on Linux on x86_64 only, not on $(uname -sm)"
  [ "${WAYLAND_DISPLAY:-}" ] || echo "Note: swoop needs Hyprland or another wlroots compositor, and this does not look like one."
  if [ -z "${SWOOP_FROM:-}" ] && [ -n "${BASH_SOURCE[0]:-}" ]; then
    source=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
    [ -f "$source/go.mod" ] && [ -d "$source/desktop" ] || source=""
  fi
  packages

  tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
  mkdir -p "$tmp/new" "$bin" "$data/swoop" "$(dirname "$entry")" "$(dirname "$icon")"
  if [ "$source" ]; then
    echo "Building swoop from $source..."
    # The libraries for speech lie beside the program, so that it does not need Go's cache.
    (cd "$source" && go build -ldflags "-extldflags '-Wl,-rpath,\$ORIGIN'" -o "$tmp/new/swoop" . &&
      cp "$(go list -m -f '{{.Dir}}' github.com/k2-fsa/sherpa-onnx-go-linux)"/lib/x86_64-unknown-linux-gnu/*.so "$tmp/new/")
    chmod u+w "$tmp/new"/*.so
    cp "$source"/desktop/swoop* "$tmp/new/"
  else
    echo "Downloading swoop..."
    curl -fL --retry 3 --progress-bar -o "$tmp/$file" "$from/$file"
    curl -fsSL --retry 3 -o "$tmp/sums" "$from/SHA256SUMS"
    (cd "$tmp" && grep " $file\$" sums | sha256sum -c --quiet -) || fail "the download is damaged; please try again"
    tar xzf "$tmp/$file" --no-same-owner -C "$tmp/new"
    for f in swoop-launch swoop.desktop swoop.svg; do # releases up to 0.2 come without them
      [ -e "$tmp/new/$f" ] || curl -fsSL --retry 3 -o "$tmp/new/$f" "$raw/$f"
    done
  fi
  chmod +x "$tmp/new/swoop" "$tmp/new/swoop-launch"
  if ldd "$tmp/new/swoop" | grep 'not found'; then fail "these libraries are missing; install them and try again"; fi

  rm -rf "$app"; mv "$tmp/new" "$app"
  ln -sfn "$app/swoop" "$bin/swoop"
  cp "$app/swoop.svg" "$icon"
  sed "s|@APP@|$app|" "$app/swoop.desktop" >"$entry"
  refresh
  echo "swoop is installed, and among your apps."
  if kill -0 "$(cat "${XDG_RUNTIME_DIR:-/nonexistent}/swoop.pid" 2>/dev/null)" 2>/dev/null; then
    echo "It is running now: end it with \"swoop stop\" and start it again to get the new version."
  fi
  case ":$PATH:" in *":$bin:"*) ;; *) echo "Add $bin to your PATH to start it as swoop in a terminal." ;; esac

  if [ -e "${XDG_CONFIG_HOME:-$HOME/.config}/swoop/config" ] && [ -d "$data/swoop/models" ]; then
    echo "It was set up before. To do that again: swoop setup"
    return
  fi
  # The script itself may come in through a pipe, so the questions go to the terminal.
  if (exec </dev/tty) 2>/dev/null; then "$bin/swoop" setup </dev/tty; else "$bin/swoop" setup; fi
}

# packages installs what is missing from the system, after sudo has asked you.
packages() {
  local c need=()
  for c in curl tar sha256sum pactl wtype; do command -v $c >/dev/null || need+=("$c"); done
  ldconfig -p | grep 'libxkbcommon\.so\.0' >/dev/null || need+=(libxkbcommon)
  if [ "$source" ]; then
    for c in go gcc pkg-config; do command -v $c >/dev/null || need+=("$c"); done
    [ -e /usr/include/xkbcommon/xkbcommon.h ] || need+=("the headers of libxkbcommon")
  fi
  [ ${#need[@]} -gt 0 ] || return 0
  local with=()
  if command -v pacman >/dev/null; then
    with=(pacman -S --needed --noconfirm curl tar coreutils libxkbcommon libpulse wtype)
    [ -z "$source" ] || with+=(gcc pkgconf)
    [ -z "$source" ] || command -v go >/dev/null || with+=(go)
  elif command -v apt-get >/dev/null; then
    with=(apt-get install -y curl tar coreutils libxkbcommon0 pulseaudio-utils wtype)
    [ -z "$source" ] || with+=(gcc pkg-config libxkbcommon-dev)
    [ -z "$source" ] || command -v go >/dev/null || with+=(golang-go)
  else
    fail "please install these first, with your package manager: ${need[*]}"
  fi
  echo "swoop needs: ${need[*]}. Installing with: sudo ${with[*]}"
  sudo "${with[@]}" </dev/tty || fail "that did not work; install them yourself and try again"
}

# refresh tells the desktop about new and removed apps. Most notice by themselves.
refresh() {
  local data="${XDG_DATA_HOME:-$HOME/.local/share}"
  if command -v update-desktop-database >/dev/null; then update-desktop-database -q "$data/applications" || true; fi
  if command -v gtk-update-icon-cache >/dev/null && [ -d "$data/icons/hicolor" ]; then gtk-update-icon-cache -qtf "$data/icons/hicolor" || true; fi
}

main "$@" # only once all of it has arrived
