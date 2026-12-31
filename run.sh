#!/bin/bash
# Builds swoop from this folder and runs it, without installing it. In WSL it is built for
# Windows, and runs there. What follows goes to swoop:
#
#   ./run.sh                  start it; the very first time it goes through the setup
#   ./run.sh setup            go through the setup again
#   ./run.sh "open a browser" do one task
#   ./run.sh stop             end the one that runs
#   ./run.sh -h               all there is
set -euo pipefail
cd "$(dirname "$0")"
fail() { echo "swoop: $*" >&2; exit 1; }
needs() { command -v "$1" >/dev/null || fail "$1 is missing. $2"; }

needs go "Get it from https://go.dev/dl"
if grep -qi microsoft /proc/version; then
  needs x86_64-w64-mingw32-g++ "Install it with: sudo apt install gcc-mingw-w64-x86-64 g++-mingw-w64-x86-64"
  if tasklist.exe /FI "IMAGENAME eq swoop.exe" 2>/dev/null </dev/null | grep -qi '^swoop\.exe'; then
    [ $# -gt 0 ] || fail "it runs already; end it first with: ./run.sh stop"
  else # Windows does not let go of a program that runs, so it is not built then
    echo "Building..." >&2
    .github/package.sh --windows out
  fi
  exec out/swoop.exe "$@"
fi
needs pkg-config "Install it, and the headers of libxkbcommon, with your package manager"
mkdir -p out
echo "Building..." >&2
go build -o out/swoop .
exec out/swoop "$@"
