#!/bin/bash
# Downloads swoop's on-device speech models (about 1.3 GB on disk).
set -euo pipefail
dir="${XDG_DATA_HOME:-$HOME/.local/share}/swoop/models"
base=https://github.com/k2-fsa/sherpa-onnx/releases/download
mkdir -p "$dir"
cd "$dir"
get() {
  [ -f "$2/tokens.txt" ] && { echo "already have $2"; return; }
  local tmp
  tmp=$(mktemp -d "$dir/.get-XXXXXX")
  curl -fL --retry 3 --progress-bar "$base/$1/$2.tar.bz2" | tar xj --no-same-owner -C "$tmp"
  mv "$tmp/$2" . && rmdir "$tmp"
}
get asr-models sherpa-onnx-nemotron-speech-streaming-en-0.6b-560ms-int8-2026-04-25
get asr-models sherpa-onnx-nemo-parakeet-tdt-0.6b-v2-int8
get tts-models vits-piper-en_US-lessac-medium
get kws-models sherpa-onnx-kws-zipformer-gigaspeech-3.3M-2024-01-01
