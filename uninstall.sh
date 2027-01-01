#!/bin/bash
# Removes swoop: the program, its icon, its extension of VS Code, and the system packages
# that install.sh added. Your settings, history and the speech models stay, unless you say
# --all.
#
#   --all            leave nothing: also settings, history, recordings, pictures and the
#                    speech models. There is no undo; it asks you to type "delete" first
#   --windows        from WSL: remove it from Windows instead
#   --keep-packages  leave the system packages
#   --dry-run        only show what would be removed
#
# Files that you made with it, such as in Documents, are yours and stay in any case. So does
# what your agents (Claude Code, Copilot) remember of their sessions.
set -euo pipefail

main() {
  local all="" windows="" packages=1 dry="" stuck="" a
  for a in "$@"; do
    case "$a" in
      --all) all=1 ;;
      --windows) windows=1 ;;
      --keep-packages) packages="" ;;
      --dry-run) dry=1 ;;
      -h | --help) sed -n '2,/^set /{/^#/s/^# \{0,1\}//p}' "$0"; return ;;
      *) fail "$a is not known; see --help" ;;
    esac
  done
  local data="${XDG_DATA_HOME:-$HOME/.local/share}" run="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"
  local app own=() leftovers=() extensions=() code=(code)
  if [ "$windows" ]; then
    command -v powershell.exe >/dev/null || fail "--windows works in WSL only"
    local local_ roaming home
    # SWOOP_WINDOWS is another place, for tests.
    if [ "${SWOOP_WINDOWS:-}" ]; then
      local_="$SWOOP_WINDOWS" roaming="$SWOOP_WINDOWS/Roaming" home="$SWOOP_WINDOWS/home"
    else
      local_=$(folder LocalApplicationData) roaming=$(folder ApplicationData) home=$(folder UserProfile)
    fi
    app="$local_/Programs/swoop"
    own=("$roaming/swoop" "$local_/swoop")
    leftovers=("$app.new" "$local_"/Temp/swoop-*)
    extensions=("$home"/.vscode/extensions/local.swoop-bridge-*)
    code=(cmd.exe /c code)
    if tasklist.exe /FI "IMAGENAME eq swoop.exe" 2>/dev/null </dev/null | grep -qi '^swoop\.exe'; then running; fi
  else
    app="$data/swoop/app"
    own=("${XDG_CONFIG_HOME:-$HOME/.config}/swoop" "$data/swoop" "${XDG_STATE_HOME:-$HOME/.local/state}/swoop")
    leftovers=("$run"/swoop-* "$run/swoop.pid" /tmp/swoop-launch.lock /tmp/swoop-bridge*)
    extensions=("$HOME"/.vscode/extensions/local.swoop-bridge-* "$HOME"/.vscode-server/extensions/local.swoop-bridge-*)
    if kill -0 "$(cat "$run/swoop.pid" 2>/dev/null)" 2>/dev/null; then running; fi
  fi

  # This is read first, as it lies among what --all removes.
  local list="$data/swoop/packages" named=()
  if [ -f "$list" ]; then mapfile -t named < <(sort -u "$list"); fi

  if [ "$all" ] && [ -z "$dry" ]; then
    echo "This deletes all that swoop has on this computer, for good:"
    for a in "${own[@]}"; do [ ! -e "$a" ] || echo "  $a ($(du -sh "$a" 2>/dev/null | cut -f1))"; done
    ask 'Type "delete" to go on: '
    [ "$answer" = delete ] || fail "nothing was removed"
  fi

  if [ -e "${extensions[0]}" ] || [ -e "${extensions[-1]}" ]; then
    if [ "$dry" ]; then
      echo "  [would remove] the extension of VS Code"
    elif (cd "$([ "$windows" ] && echo /mnt/c || echo /)" && "${code[@]}" --uninstall-extension local.swoop-bridge) </dev/null >/dev/null 2>&1; then
      echo "  [removed] the extension of VS Code"
    else
      echo "  The extension of VS Code is still there. Remove it with: code --uninstall-extension local.swoop-bridge"
    fi
  fi
  drop "$app" "${leftovers[@]}"
  if [ "$windows" ]; then
    if [ -z "${SWOOP_WINDOWS:-}" ]; then off_path "$(wslpath -w "$local_")\\Programs\\swoop"; fi
  else
    drop "$HOME/.local/bin/swoop" "$data/applications/swoop.desktop" "$data/icons/hicolor/scalable/apps/swoop.svg"
    [ "$dry" ] || refresh
  fi
  [ -z "$all" ] || drop "${own[@]}"

  if [ "$packages" ] && [ ${#named[@]} -gt 0 ]; then remove_packages; fi
  if [ -z "$dry" ]; then rmdir "$data/swoop" 2>/dev/null || true; fi # if nothing is left in it
  if [ "$dry" ]; then
    echo "Nothing was changed."
  elif [ "$stuck" ]; then
    fail "not everything could be removed; close what uses it, and run this again"
  elif [ "$all" ]; then
    echo "swoop is gone, and all that it kept."
  else
    echo "swoop is removed. Your settings, history and the speech models are still there; --all removes them too."
  fi
}

fail() { echo "swoop: $*" >&2; exit 1; }
running() { [ "$dry" ] && echo "  swoop is running; it has to be stopped first" || fail "swoop is running; end it first with: swoop stop"; }

ask() { # the script itself may come in through a pipe
  answer=""
  if [ "${BASH_SOURCE[0]:-}" ]; then read -rp "$1" answer || true; else read -rp "$1" answer </dev/tty || true; fi
}

drop() {
  local f
  for f in "$@"; do
    [ -e "$f" ] || [ -L "$f" ] || continue
    if [ "$dry" ]; then
      echo "  [would remove] $f"
    elif gone "$f"; then
      echo "  [removed] $f"
    else
      echo "  [still there] $f"
      stuck=1
    fi
  done
}

# gone removes something. Windows holds on to a folder for some seconds after its last use.
gone() {
  local i
  for i in 1 2 3 4 5 6; do
    rm -rf -- "$1" 2>/dev/null && return
    [ "$windows" ] || break
    sleep 1
  done
  return 1
}

folder() { wslpath "$(powershell.exe -NoProfile -Command "[Environment]::GetFolderPath('$1')" </dev/null | tr -d '\r')"; }

# off_path takes a folder out of the user's PATH on Windows, and leaves the rest as written.
off_path() {
  if [ "$dry" ]; then echo "  [would remove] $1 from your PATH on Windows, if it is there"; return; fi
  powershell.exe -NoProfile -Command "
    \$k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', \$true)
    \$p = [string]\$k.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    \$q = (\$p -split ';' | Where-Object { \$_ -ne '$1' }) -join ';'
    if (\$q -ne \$p) {
      \$k.SetValue('Path', \$q, 'ExpandString')
      [Environment]::SetEnvironmentVariable('swoop_installed', \$null, 'User') # tells programs to read it again
      Write-Output '  [removed] $1 from your PATH on Windows'
    }" </dev/null | tr -d '\r'
}

remove_packages() {
  local with=()
  if command -v pacman >/dev/null; then with=(pacman -Rs); else with=(apt-get remove --autoremove); fi
  if [ "$dry" ]; then echo "  [would remove] the packages ${named[*]}"; return; fi
  echo "These packages came with swoop: ${named[*]}"
  echo "Look at the list before you say yes: other programs may use them by now."
  if sudo "${with[@]}" "${named[@]}"; then rm -f "$list"; else echo "The packages were not removed."; fi
}

refresh() {
  if command -v update-desktop-database >/dev/null; then update-desktop-database -q "$data/applications" || true; fi
  if command -v gtk-update-icon-cache >/dev/null && [ -d "$data/icons/hicolor" ]; then gtk-update-icon-cache -qtf "$data/icons/hicolor" || true; fi
}

main "$@" # only once all of it has arrived
