# Live Tell demos

The `.tape` files in this directory are executable VHS recordings, not pre-rendered terminal artwork. They type commands into a real shell and invoke the native Tell Go executable built from this checkout.

The recording workflow first runs the native Go test suite, builds `releases/tell-linux-amd64`, and smoke-tests every behavior shown in the clips. It then records four sessions:

- **First run:** native version, hello-world and the language feature example.
- **Development loop:** source checking, Tell source tests, AOT bytecode compilation and bytecode execution.
- **Interactive REPL:** persistent variables, string interpolation, expression evaluation and built-in help.
- **Native JIT:** typed Tell code executed by the Linux x86-64 JIT backend with runtime statistics.

The MP4 masters are rendered at 2560 × 1440 and 60 fps. README GIF previews are derived from those MP4 recordings. Re-record with `./scripts/record-demos.sh` on a Linux x86-64 machine with Go, Docker and FFmpeg installed.
