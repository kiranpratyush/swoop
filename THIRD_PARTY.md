# Third-party software and models

swoop's own source is under the [MIT licence](LICENSE). It builds on the work of others, which keeps its own terms.

## Libraries

| Used for | Library | Licence |
| --- | --- | --- |
| Speech | [sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx) and its Go bindings | Apache 2.0 |
| | [ONNX Runtime](https://github.com/microsoft/onnxruntime), inside it | MIT |
| | [espeak-ng](https://github.com/espeak-ng/espeak-ng), inside it | **GPL 3.0 or later** |
| Claude API | [anthropic-sdk-go](https://github.com/anthropics/anthropic-sdk-go) | MIT and Apache 2.0, see its files |
| Tools of other programs | [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk) | MIT and Apache 2.0, see its files |
| Browser | [coder/websocket](https://github.com/coder/websocket) | ISC |
| Windows pipes | [go-winio](https://github.com/microsoft/go-winio) | MIT |
| Icons on slides and diagrams | [Lucide](https://lucide.dev), some from [Feather](https://feathericons.com), repacked in `internal/studio/icons` with their licence | ISC and MIT |
| Drawing, system calls | golang.org/x/image, x/sys, x/text, x/sync | BSD 3-Clause |
| Keyboard layouts on Linux | [libxkbcommon](https://github.com/xkbcommon/libxkbcommon), from your system | MIT |

`go.mod` lists them all, with the smaller ones that these bring along (MIT, BSD and Apache 2.0).

The speech library has espeak-ng compiled into it. A program built and shared together with that library, such as the ready-made packages under Releases, is therefore passed on under the GPL 3.0 as a whole; swoop's source in this repository stays MIT. The packages carry the licence texts, and their corresponding source is this repository at the commit they were built from, together with sherpa-onnx at the version in `go.mod`.

## Speech models

`swoop setup` downloads these from the sherpa-onnx project to your computer. They are not part of this repository.

| Model | Role | Licence |
| --- | --- | --- |
| [Nemotron Speech Streaming 0.6B](https://huggingface.co/nvidia/nemotron-speech-streaming-en-0.6b), NVIDIA | words as you speak | [NVIDIA Open Model License](https://www.nvidia.com/en-us/agreements/enterprise-software/nvidia-open-model-license/) |
| [Parakeet TDT 0.6B v2](https://huggingface.co/nvidia/parakeet-tdt-0.6b-v2), NVIDIA | second hearing | CC BY 4.0 |
| Zipformer keyword spotter (GigaSpeech), k2-fsa | "stop" | Apache 2.0 |
| Piper voice "LJSpeech" | replies aloud, with `-speak` | trained on the public-domain [LJ Speech](https://keithito.com/LJ-Speech-Dataset/) recordings |

## Names

Claude, Copilot, Skydive, Gemini, Hyprland, Omarchy, Windows and other names belong to their owners. swoop is an independent project and is not affiliated with or endorsed by them.
