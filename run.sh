#!/bin/bash
# Builds swoop from this folder and runs it, without installing it. On Linux it runs there; in
# WSL it is built for Windows and runs on Windows. Ctrl+C ends it.
# The first time, it goes through the setup.
set -euo pipefail
cd "$(dirname "$0")"
needs() { command -v "$1" >/dev/null || { echo "swoop: $1 is missing. $2" >&2; exit 1; }; }

needs go "Get it from https://go.dev/dl"
if grep -qi microsoft /proc/version; then
  needs x86_64-w64-mingw32-g++ "Install it with: sudo apt install gcc-mingw-w64-x86-64 g++-mingw-w64-x86-64"
  if tasklist.exe /FI "IMAGENAME eq swoop.exe" 2>/dev/null </dev/null | grep -qi '^swoop\.exe'; then
    echo "swoop: it runs already; end that one first" >&2
    exit 1
  fi
  echo "Building swoop for Windows..."
  .github/package.sh --windows out
  appdata=$(wslpath "$(powershell.exe -NoProfile -Command '$env:APPDATA' </dev/null | tr -d '\r')")
  [ -f "$appdata/swoop/config" ] || out/swoop.exe setup
  exec out/swoop.exe
fi
needs pkg-config "Install it, and the headers of libxkbcommon, with your package manager"
echo "Building swoop..."
mkdir -p out
go build -o out/swoop .
[ -f "${XDG_CONFIG_HOME:-$HOME/.config}/swoop/config" ] || out/swoop setup
exec out/swoop
