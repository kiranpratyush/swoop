#!/bin/bash
# Builds swoop with the libraries and licence texts it is passed on with: package.sh DIR
# On Linux and in WSL, "package.sh --windows DIR" builds the one for Windows.
set -euo pipefail
if [ "$1" = --windows ]; then
  shift
  export GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc CXX=x86_64-w64-mingw32-g++
fi
out=$1; mkdir -p "$out/licences"
module() { go list -m -f '{{.Dir}}' "$1"; }
unix() { if command -v cygpath >/dev/null; then cygpath "$1"; else echo "$1"; fi; }
if [ "$(go env GOOS)" = windows ]; then
  go build -trimpath -ldflags "-s -w" -o "$out/swoop.exe" .
  cp -f "$(unix "$(module github.com/k2-fsa/sherpa-onnx-go-windows)")"/lib/x86_64-pc-windows-gnu/*.dll "$out/" # -f, as those of Go are read-only
  for d in libgcc_s_seh-1.dll libstdc++-6.dll libwinpthread-1.dll; do
    # On Linux they are with the cross compiler, and there with 24 MB for debuggers.
    f=$(which $d 2>/dev/null || "${CC:-gcc}" -print-file-name=$d)
    if [ -f "$f" ]; then cp -f "$f" "$out/"; "$("${CC:-gcc}" -print-prog-name=strip)" --strip-unneeded "$out/$d"; fi
  done
else
  go build -trimpath -ldflags "-s -w" -o "$out/swoop" .
  cp -f "$(module github.com/k2-fsa/sherpa-onnx-go-linux)"/lib/x86_64-unknown-linux-gnu/*.so "$out/"
  chmod u+w "$out"/*.so
  patchelf --set-rpath '$ORIGIN' "$out/swoop" "$out"/*.so
  cp desktop/swoop* "$out/" # the icon, and what it starts
fi
cp LICENSE THIRD_PARTY.md "$out/licences/"
cp .github/licences/GPL-3.0.txt "$out/licences/espeak-ng-GPL-3.0.txt"
go list -deps -f '{{with .Module}}{{if .Dir}}{{.Path}} {{.Dir}}{{end}}{{end}}' . | sort -u | while read -r m d; do
  for f in "$(unix "$d")"/LICEN[CS]E* "$(unix "$d")"/NOTICE*; do
    if [ -f "$f" ]; then cp -f "$f" "$out/licences/$(echo "$m" | tr / _)-$(basename "$f")"; fi
  done
done
chmod -R u+w "$out/licences"
git rev-parse HEAD > "$out/licences/built-from-commit.txt"
