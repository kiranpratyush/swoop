#!/bin/bash
# Installs swoop for the current user, or updates it, with an icon among your apps, and
# walks through its setup:
#   curl -fsSL https://raw.githubusercontent.com/kiranpratyush/swoop/main/install.sh | bash
# That takes the latest release. Started from a copy of the repository, it builds that:
#   git clone https://github.com/kiranpratyush/swoop && swoop/install.sh
#
#   --windows      from WSL: install it on Windows, where it then runs
#   --release      take the latest release, also from a copy of the repository
#   --no-packages  do not install missing system packages, only name them
#   --no-setup     do not go through the setup now (later: swoop setup)
#
# Remove it with uninstall.sh.
set -euo pipefail

main() {
  local from="${SWOOP_FROM:-https://github.com/kiranpratyush/swoop/releases/latest/download}" # another place, for tests
  local raw=https://raw.githubusercontent.com/kiranpratyush/swoop/main/desktop
  local file=swoop-linux-x86_64.tar.gz
  local data="${XDG_DATA_HOME:-$HOME/.local/share}" bin="$HOME/.local/bin"
  local app="$data/swoop/app" entry="$data/applications/swoop.desktop" icon="$data/icons/hicolor/scalable/apps/swoop.svg"
  local source=""
  fail() { echo "swoop: $*" >&2; exit 1; }

  local windows="" release="" setup=1 packages=1 a
  for a in "$@"; do
    case "$a" in
      --windows) windows=1; file=swoop-windows-x86_64.zip ;;
      --release) release=1 ;;
      --no-packages) packages="" ;;
      --no-setup) setup="" ;;
      -h | --help) sed -n '2,/^set /{/^#/s/^# \{0,1\}//p}' "$0"; return ;;
      *) fail "$a is not known; see --help" ;;
    esac
  done

  [ "$(uname -s)-$(uname -m)" = Linux-x86_64 ] || fail "it runs on Linux on x86_64 only, not on $(uname -sm)"
  if [ "$windows" ]; then
    command -v powershell.exe >/dev/null || fail "--windows works in WSL only"
  elif grep -qi microsoft /proc/version; then
    fail "swoop cannot see or use the screen from inside WSL. Install it on Windows, from here: install.sh --windows"
  elif [ -z "${WAYLAND_DISPLAY:-}" ]; then
    echo "Note: swoop needs Hyprland or another wlroots compositor, and this does not look like one."
  fi
  if [ -z "${SWOOP_FROM:-}$release" ] && [ -n "${BASH_SOURCE[0]:-}" ]; then
    source=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
    [ -f "$source/go.mod" ] && [ -d "$source/desktop" ] || source=""
  fi
  packages

  tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
  mkdir -p "$tmp/new"
  if [ "$source" ] && [ "$windows" ]; then
    echo "Building swoop for Windows from $source..."
    (cd "$source" && GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc CXX=x86_64-w64-mingw32-g++ .github/package.sh "$tmp/new")
  elif [ "$source" ]; then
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
    if [ "$windows" ]; then unzip -q "$tmp/$file" -d "$tmp/new"; else tar xzf "$tmp/$file" --no-same-owner -C "$tmp/new"; fi
    [ "$windows" ] || for f in swoop-launch swoop.desktop swoop.svg; do # releases up to 0.2 come without them
      [ -e "$tmp/new/$f" ] || curl -fsSL --retry 3 -o "$tmp/new/$f" "$raw/$f"
    done
  fi
  if [ "$windows" ]; then on_windows; return; fi
  chmod +x "$tmp/new/swoop" "$tmp/new/swoop-launch"
  if ldd "$tmp/new/swoop" | grep 'not found'; then fail "these libraries are missing; install them and try again"; fi

  mkdir -p "$bin" "$data/swoop" "$(dirname "$entry")" "$(dirname "$icon")"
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
  if [ -z "$setup" ]; then echo "Set it up with: swoop setup"; return; fi
  # The script itself may come in through a pipe, so the questions go to the terminal.
  if (exec </dev/tty) 2>/dev/null; then "$bin/swoop" setup </dev/tty; else "$bin/swoop" setup; fi
}

# on_windows puts the program where install.ps1 does.
on_windows() {
  local home app had
  # SWOOP_WINDOWS is another place, for tests.
  home="${SWOOP_WINDOWS:-$(wslpath "$(powershell.exe -NoProfile -Command '[Environment]::GetFolderPath("LocalApplicationData")' | tr -d '\r')")}"
  [ -d "$home" ] || fail "the folder for programs on Windows was not found"
  app="$home/Programs/swoop"; had=$([ -d "$home/swoop/models" ] && echo 1 || true)
  if tasklist.exe /FI "IMAGENAME eq swoop.exe" 2>/dev/null </dev/null | grep -qi '^swoop\.exe'; then fail "swoop is running on Windows; stop it first"; fi
  rm -rf "$app.new"; mkdir -p "$app.new"
  cp -r "$tmp/new/." "$app.new/"
  for _ in 1 2 3 4 5 6; do # Windows holds on to a folder for some seconds after its last use
    if rm -rf "$app" 2>/dev/null; then break; fi
    sleep 1
  done
  rm -rf "$app" && mv "$app.new" "$app" || fail "$app is in use; close what uses it, and run this again"
  if [ -z "${SWOOP_WINDOWS:-}" ]; then on_path "$(wslpath -w "$app")"; fi
  echo "swoop is installed on Windows, in $(wslpath -w "$app"). Open a new terminal there to start it as swoop."
  if [ "$had" ]; then
    echo "It was set up before. To do that again, on Windows: swoop setup"
  elif [ "$setup" ] && (exec </dev/tty) 2>/dev/null; then
    (cd "$app" && ./swoop.exe setup </dev/tty)
  else
    echo "Set it up there with: swoop setup"
  fi
}

# on_path adds a folder to the user's PATH on Windows. What else is in it stays as it is
# written, also names such as %USERPROFILE%.
on_path() {
  powershell.exe -NoProfile -Command "
    \$k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', \$true)
    \$p = [string]\$k.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    if ((\$p -split ';') -notcontains '$1') {
      \$k.SetValue('Path', (\$p.TrimEnd(';') + ';$1').TrimStart(';'), 'ExpandString')
      [Environment]::SetEnvironmentVariable('swoop_installed', \$null, 'User') # tells programs to read it again
    }" </dev/null
}

# packages installs what is missing from the system, after sudo has asked you, and notes what
# was new, for uninstall.sh.
packages() {
  local c need=()
  for c in curl sha256sum; do command -v $c >/dev/null || need+=("$c"); done
  if [ "$windows" ]; then
    if [ "$source" ]; then
      for c in go x86_64-w64-mingw32-gcc x86_64-w64-mingw32-g++; do command -v $c >/dev/null || need+=("$c"); done
    else
      command -v unzip >/dev/null || need+=(unzip)
    fi
  else
    for c in tar pactl wtype; do command -v $c >/dev/null || need+=("$c"); done
    ldconfig -p | grep 'libxkbcommon\.so\.0' >/dev/null || need+=(libxkbcommon)
    if [ "$source" ]; then
      for c in go gcc pkg-config; do command -v $c >/dev/null || need+=("$c"); done
      [ -e /usr/include/xkbcommon/xkbcommon.h ] || need+=("the headers of libxkbcommon")
    fi
  fi
  [ ${#need[@]} -gt 0 ] || return 0
  [ "$packages" ] || fail "please install these first: ${need[*]}"
  local with=() names=() new=()
  if command -v pacman >/dev/null; then
    with=(pacman -S --needed --noconfirm) names=(curl coreutils)
    if [ "$windows" ]; then
      if [ "$source" ]; then names+=(mingw-w64-gcc); else names+=(unzip); fi
    else
      names+=(tar libxkbcommon libpulse wtype)
      [ -z "$source" ] || names+=(gcc pkgconf)
    fi
    [ -z "$source" ] || command -v go >/dev/null || names+=(go)
    for c in "${names[@]}"; do pacman -Q "$c" >/dev/null 2>&1 || new+=("$c"); done
  elif command -v apt-get >/dev/null; then
    with=(apt-get install -y) names=(curl coreutils)
    if [ "$windows" ]; then
      if [ "$source" ]; then names+=(gcc-mingw-w64-x86-64 g++-mingw-w64-x86-64); else names+=(unzip); fi
    else
      names+=(tar libxkbcommon0 pulseaudio-utils wtype)
      [ -z "$source" ] || names+=(gcc pkg-config libxkbcommon-dev)
    fi
    [ -z "$source" ] || command -v go >/dev/null || names+=(golang-go)
    for c in "${names[@]}"; do [ "$(dpkg-query -W -f='${db:Status-Status}' "$c" 2>/dev/null)" = installed ] || new+=("$c"); done
  else
    fail "please install these first, with your package manager: ${need[*]}"
  fi
  echo "swoop needs: ${need[*]}. Installing with: sudo ${with[*]} ${names[*]}"
  if (exec </dev/tty) 2>/dev/null; then sudo "${with[@]}" "${names[@]}" </dev/tty; else sudo "${with[@]}" "${names[@]}"; fi || fail "that did not work; install them yourself and try again"
  mkdir -p "$data/swoop"
  printf '%s\n' "${new[@]}" >>"$data/swoop/packages"
}

# refresh tells the desktop about new and removed apps. Most notice by themselves.
refresh() {
  local data="${XDG_DATA_HOME:-$HOME/.local/share}"
  if command -v update-desktop-database >/dev/null; then update-desktop-database -q "$data/applications" || true; fi
  if command -v gtk-update-icon-cache >/dev/null && [ -d "$data/icons/hicolor" ]; then gtk-update-icon-cache -qtf "$data/icons/hicolor" || true; fi
}

main "$@" # only once all of it has arrived
