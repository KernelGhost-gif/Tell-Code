# Tell Studio

Tell Studio is a Rust desktop editor built with GPUI. It provides a single-file
source buffer, save and run controls, off-thread Go runtime execution, an
optional TellC/LLVM AOT run, a TellC language-server connection when available,
and Glassline trace/rewind views.

## Glassline execution view

The Go CLI's `tell trace --jsonl` stream feeds source-line value lenses,
program stdout, an execution timeline, and persisted Run Rewind history.
Statement and stdout events carry nested loop coordinates (stable loop IDs and
one-based iterations). Statement events include before/after binding deltas
and bounded value fingerprints, including collection-content changes that
preserve a collection's visible shape. Run Rewind compares repeated statements
using their loop paths rather than guessing iterations from source-line
repetition.

Run Rewind restores a saved completed-run snapshot and compares it with another
saved run. It is not instruction-level reverse execution, a live heap snapshot,
or a way to undo filesystem, process, network, or foreign-code side effects.
Traces are bounded and intentionally use previews/fingerprints instead of
serializing arbitrary runtime objects.

## Language server

Studio can connect to `tell-lsp` through `TELL_LSP_EXECUTABLE` and uses
`TELL_C_EXECUTABLE` for the separate TellC compiler. TellC diagnostics cover
the typed TellC subset; they do not imply grammar or runtime parity with the
dynamic Go language.

## Build

Install Rust and the platform development packages required by GPUI, then run:

```sh
cargo run --manifest-path studio/Cargo.toml -- path/to/program.tell
cargo test --manifest-path studio/Cargo.toml
```

Set `TELL_NATIVE_EXECUTABLE` to use a particular Go runtime binary. Studio
remains a single-buffer editor foundation; project workspaces, source-level
breakpoints and stepping, arbitrary runtime-state restoration, and complete
Go/TellC semantic unification are not implemented.

## Execution Rewind and runtime reports

Completed interpreter traces are retained in bounded JSONL history under the platform
user-data directory. Set `TELL_STUDIO_DATA_DIR` to choose a different location.
Use **Rewind ← / →** to browse runs for the current source file. Adjacent runs are
compared by statement source and execution occurrence, with binding deltas and explicit
loop iteration coordinates when emitted by the runtime.

The report toolbar runs `tell effects --json <file>`, `tell jit-inspect --json`,
`tell xray --json <file>`, and `tell race --json --conformance --root <repo>`.
Reports are consumed as JSON v1. Missing producers display an unavailable state rather
than synthetic results. Race Engines opens a conformance leaderboard and can be closed
with the same control.
