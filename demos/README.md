# README section recordings

There is one real MP4 recording for each of the 13 main sections in the repository README. Each clip is placed directly below its matching heading; the layout is vertical, not a table.

Every tape opens a real Bash shell, types the commands on screen, and runs the repository's native Tell executable or inspects the actual checked-in documentation and source files. No terminal output is drawn, composited, or fabricated.

## Recordings

1. **Code should explain itself** — A real first run: native version and the hello-world program.
2. **Why Tell?** — Sentence-shaped source code followed by its actual runtime output.
3. **Quick start** — Version check, source validation and running a first program.
4. **The language** — The language-core example and a real recursive Tell function.
5. **What you get** — Functions, collections, modules and object-oriented examples executing.
6. **How it works** — Interpreter execution, AOT bytecode compilation and the native JIT.
7. **The wider Tell toolchain** — The native Go runtime, TellC, Tell Studio and the compatibility runtime.
8. **Examples worth opening** — A sequence of checked-in Tell examples run by the native CLI.
9. **Documentation** — The actual language specification, execution-engine guide and CLI docs.
10. **Build and test** — Go package tests, vet checks and Tell source tests.
11. **Project status** — Repository history, engineering audit and current native runtime version.
12. **Contributing** — The validation and test commands used before a change is submitted.
13. **License** — The repository's MIT license and third-party notices.

The MP4 masters target **2560 × 1440 at 25 fps**. Each README GIF preview is derived from its matching MP4 using FFmpeg. Run `./scripts/record-demos.sh` on Linux with Go, Docker and FFmpeg to rebuild the videos. Preflight validates the native build and all Tell programs used in the recordings before VHS captures them.
