<div align="center">

<img src="assets/tell-banner-dark.svg" alt="Tell Code" width="100%">

<p>
  <a href="https://github.com/KernelGhost-gif/Tell-Code/actions/workflows/native.yml"><img alt="Native runtime CI" src="https://github.com/KernelGhost-gif/Tell-Code/actions/workflows/native.yml/badge.svg?branch=main"></a>
  <a href="https://github.com/KernelGhost-gif/Tell-Code/actions/workflows/studio.yml"><img alt="Tell Studio CI" src="https://github.com/KernelGhost-gif/Tell-Code/actions/workflows/studio.yml/badge.svg?branch=main"></a>
  <a href="https://github.com/KernelGhost-gif/Tell-Code/actions/workflows/tellc.yml"><img alt="TellC LLVM CI" src="https://github.com/KernelGhost-gif/Tell-Code/actions/workflows/tellc.yml/badge.svg?branch=main"></a>
  <a href="https://github.com/KernelGhost-gif/Tell-Code"><img alt="Repository visitors" src="https://hits.sh/github.com/KernelGhost-gif/Tell-Code.svg?style=flat&amp;color=72e7ff&amp;label=Visitors"></a>
</p>

<p>
  <a href="#quick-start">Quick start</a> ·
  <a href="#the-language">Language</a> ·
  <a href="#what-you-get">Features</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#perks-and-quirks">Perks &amp; quirks</a> ·
  <a href="#project-status">Status</a> ·
  <a href="#documentation">Docs</a> ·
  <a href="#contributing">Contribute</a>
</p>

</div>

---

## Code should explain itself

<p align="center">
  <a href="assets/demos/01-code-should-explain-itself.mp4">
    <img src="assets/demos/01-code-should-explain-itself.gif" alt="Animated syntax card showing a Tell greeting and its runtime output." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/01-code-should-explain-itself.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


Tell is a programming language built around one simple idea: **make everyday code read more like clear instructions without giving up the structure of a real language.**

It has variables, functions, loops, collections, modules, errors, tests, a command-line interface and a native runtime. Its sentence-shaped syntax is defined and parsed—not guessed from free-form English.

```tell
Let developer be "Ada".
Let project be "something wonderful".

Say "Hello, {developer}."
Say "Let's build {project}."
```

```text
Hello, Ada.
Let's build something wonderful.
```

Tell is not an AI prompt interpreter, a pseudocode renderer, or a wrapper around Python. The primary runtime is a standalone Go executable.

## Why Tell?

<p align="center">
  <a href="assets/demos/02-why-tell.mp4">
    <img src="assets/demos/02-why-tell.gif" alt="A visual comparison of conventional syntax and Tell's sentence-shaped form." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/02-why-tell.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


- **Readable by design.** Statements such as `Let total be 0.` and `For each item in items:` put intent close to the code.
- **Still a programming language.** Functions, recursion, closures, collections, modules, classes, error handling and source diagnostics are part of the implementation.
- **Native execution.** Run ordinary Tell programs with a self-contained Go binary; Python is not needed for the core runtime.
- **More than one execution path.** Interpret source, compile a supported subset to portable bytecode, or experiment with a small native JIT tier.
- **Reuse existing ecosystems.** Optional Python and JavaScript bridges let Tell call functions from installed modules.

## Quick start

<p align="center">
  <a href="assets/demos/03-quick-start.mp4">
    <img src="assets/demos/03-quick-start.gif" alt="Four-step graphical walkthrough from download to first run." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/03-quick-start.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


### 1. Get the native executable

Prebuilt Go runtime binaries are included for six OS/CPU combinations:

| Platform | Binary |
|---|---|
| Linux x86-64 | [tell-linux-amd64](releases/tell-linux-amd64) |
| Linux ARM64 | [tell-linux-arm64](releases/tell-linux-arm64) |
| macOS Intel | [tell-darwin-amd64](releases/tell-darwin-amd64) |
| macOS Apple Silicon | [tell-darwin-arm64](releases/tell-darwin-arm64) |
| Windows x86-64 | [tell-windows-amd64.exe](releases/tell-windows-amd64.exe) |
| Windows ARM64 | [tell-windows-arm64.exe](releases/tell-windows-arm64.exe) |

For example, download the Linux x86-64 binary:

```sh
curl -fL -o tell https://github.com/KernelGhost-gif/Tell-Code/raw/refs/heads/main/releases/tell-linux-amd64
chmod +x tell
./tell examples/hello.tell
```

On Windows, download [tell-windows-amd64.exe](releases/tell-windows-amd64.exe) and run:

```powershell
.\tell-windows-amd64.exe examples\hello.tell
```

The native executable does not need a separately installed Go or Python runtime. Python or Node.js is needed only when a program explicitly uses the corresponding interoperability bridge. Check the binary with `tell --version`. Verify downloaded files with the [SHA-256 checksums](releases/SHA256SUMS).

### 2. Try the CLI

```sh
tell examples/hello.tell          # run a program
tell check examples/features.tell # check without executing
tell repl                         # interactive shell
tell test examples                # run Tell source tests
tell format examples/hello.tell   # format a source file
tell --version                    # print the version
```

The native REPL keeps variables and functions between entries, accepts multiline blocks, prints `Say` output immediately, and remembers the latest bare expression result as `_`.

### 3. Make a project

```sh
tell new hello-world
tell run hello-world/main.tell
tell test hello-world
```

`tell new` and `tell init` create a small project scaffold with a manifest, entrypoint, smoke test, and an empty `Lunafile` JSON package list. Optional package operations can be delegated to [Luna](https://github.com/Neonwave175/Luna) with `tell pkg`; see [Package Management](docs/PACKAGES.md).

## The language

<p align="center">
  <a href="assets/demos/04-the-language.mp4">
    <img src="assets/demos/04-the-language.gif" alt="Tell language building blocks and a recursive factorial example." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/04-the-language.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


Tell keeps common operations approachable while allowing familiar symbols in expressions.

| Tell syntax | Meaning |
|---|---|
| `Let score be 10.` | Declare a variable |
| `Set score to score plus 5.` | Update a value |
| `Say "Hello".` | Print output |
| `If ready:` / `Otherwise:` | Branch |
| `For each item in items:` | Iterate |
| `Repeat 3 times:` | Repeat |
| `To greet(name):` | Define a function |
| `Give back value.` | Return |
| `Use the module "helpers.tell" as helpers.` | Import a local module |

Word operators and conventional operators can be used together:

| Tell | Equivalent |
|---|---|
| `a plus b` | `a + b` |
| `a times b` | `a * b` |
| `a divided by b` | `a / b` |
| `a is equal to b` | `a == b` |
| `a is at least b` | `a >= b` |
| `a and b` / `a or b` / `not a` | Boolean logic |

A slightly bigger example:

```tell
To average(values):
    Let total be 0.
    For each value in values:
        Set total to total plus value.
    End loop.
    Give back total divided by len(values).
End function.

Let scores be [12, 18, 24, 30].
Let result be the result of average with scores.
Say "Average score: {result}."
```

Explore [more examples](examples/) or read the [language specification](docs/LANGUAGE_SPECIFICATION.md) for the exact grammar and implemented behavior.

## What you get

<p align="center">
  <a href="assets/demos/05-what-you-get.mp4">
    <img src="assets/demos/05-what-you-get.gif" alt="Animated map of Tell's language features, collections and tooling." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/05-what-you-get.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


| Area | Available today |
|---|---|
| Core language | Variables, expressions, branches, loops, functions, recursion, closures, named/default arguments and collections |
| Data structures | Lists, tuples, sets, dictionaries, slicing, indexed updates and multiple assignment |
| Objects | Constructors, fields, instance methods, single inheritance and overrides |
| Modules | Relative local `.tell` imports with public exports and import caching |
| Errors and tests | `Try` / `Raise`, source diagnostics, `Check that` and a Tell source-test runner |
| Standard library | Math, random, statistics, JSON, date/time and CSV APIs, with runtime-specific differences |
| CLI | Run, check, format, test, REPL, project scaffolding and bytecode build |
| Packages | Embedded cross-language catalogue with search, info, add and optional Luna install, remove, list, update and manifest sync |
| Type checks | Optional conservative checks for statically knowable declarations and values |

See [Collections](docs/COLLECTIONS.md), [Objects and Classes](docs/OBJECTS_AND_CLASSES.md), and the [Standard Library](docs/STANDARD_LIBRARY.md) for details.

## How it works

<p align="center">
  <a href="assets/demos/06-how-it-works.mp4">
    <img src="assets/demos/06-how-it-works.gif" alt="Visual pipeline for parsing, interpretation, bytecode and the experimental JIT." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/06-how-it-works.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


The Go runtime is the primary implementation. The execution options are deliberately different:

| Path | What it does | Current boundary |
|---|---|---|
| Interpreter | Executes Tell source directly | Default and broadest Go-runtime path |
| AOT bytecode | Compiles a supported subset into versioned `.tbc` files | Runs on the Go VM; not a standalone native executable |
| Native JIT | Compiles eligible hot typed numeric functions | Initial Linux x86-64 subset; unsupported functions fall back |

Try the experimental JIT path with the included typed example:

```sh
tell --typed --engine jit native/examples/jit-numeric.tell
tell --typed --engine auto --jit-threshold 24 --jit-stats native/examples/jit-numeric.tell
```

The first JIT backend is intentionally narrow: it targets eligible straight-line numeric functions with explicit `number` or `decimal` signatures. It does not compile arbitrary Tell programs. The [execution-engine guide](docs/EXECUTION_ENGINES.md) describes the supported operations, fallback rules and benchmark limits.

### Optional Python and JavaScript bridges

Tell can call public functions from installed Python and Node.js modules:

```tell
Use the Python library called statistics as stats.
Say stats.mean([12, 18, 24, 30]).

Use the JavaScript library called node:path as paths.
Say paths.basename("/projects/tell/main.tell").
```

The host runtimes and packages must already be installed. Calls cross a JSON boundary and execute in separate processes. This is interoperability—not a universal foreign-language runtime. See [Interoperability](docs/INTEROPERABILITY.md).

## The wider Tell toolchain

<p align="center">
  <a href="assets/demos/07-the-wider-tell-toolchain.mp4">
    <img src="assets/demos/07-the-wider-tell-toolchain.gif" alt="Graphical map of the Go runtime, TellC, Tell Studio and legacy Python runtime." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/07-the-wider-tell-toolchain.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


The repository contains several related projects. They have different maturity levels and language boundaries.

### Tell — native Go runtime

The recommended way to run and develop ordinary Tell programs. It contains the parser, interpreter, CLI, REPL, bytecode compiler/VM and initial JIT tier.

### TellC — experimental LLVM compiler

TellC is a separate C++17 compiler for a strongly typed Tell dialect. It generates LLVM IR and can produce native executables; supported configurations also provide JIT execution. Its syntax and type model are distinct from the Go runtime's dynamic language. Programs are not automatically interchangeable.

TellC can call compatible prebuilt C/C++ libraries through C-ABI wrappers. It does not compile arbitrary C++ source or expose C++ classes and templates directly. See [TellC](TellC/README.md) and its [build guide](TellC/docs/BUILDING.md).

### Tell Studio — Glassline editor

Tell Studio is a Rust/GPUI single-file editor with native Go execution, optional TellC/LLVM AOT comparison, a TellC language-server connection, and Glassline trace/rewind views. Glassline shows statement-level binding deltas, nested loop iteration paths, output, and persisted run-to-run comparisons. Run Rewind restores completed-run snapshots; it is not instruction-level reverse execution or a sandbox. See [Tell Studio](studio/README.md).

### Legacy Python runtime

The Python implementation remains as a deprecated compatibility path. New language features target the Go runtime.

## Perks and quirks

Tell aims to make the common path convenient without pretending every subsystem is equally mature. The following notes are part of the feature contract, not fine print.

### Practical perks

- **A native-first workflow.** The main Go executable runs ordinary Tell programs without Python or Go installed on the target machine. Downloaded binaries can be checked against the repository's SHA-256 manifest.
- **A useful CLI, not just an interpreter.** Run files or stdin, validate without execution, format source, run source-level tests, keep a persistent REPL, scaffold projects and build supported programs to bytecode.
- **A language with real structure.** Functions can recurse and close over lexical variables; the object model includes constructors, fields, methods, single inheritance and overrides. Local modules have public exports and per-run import caching.
- **A bridge to existing tools.** Tell can call public functions from installed Python and Node.js modules. Its package commands can search/install from supported native registries or delegate recipe builds to Luna.
- **A visible development trail.** The repository includes runnable examples, a shared conformance corpus, unit/integration tests, build workflows, architecture notes and animated graphical explainers in GIF and MP4 form.

### Known quirks and boundaries

| Feature | What to know |
|---|---|
| Sentence-shaped syntax | Tell is not free-form English and does not interpret arbitrary instructions. Use the documented keywords, block forms, delimiters and punctuation. Some statement parsing is still line-oriented while the grammar is being unified. |
| Dynamic and typed Tell | Dynamic Tell is the default. The Go runtime's `--typed` mode is opt-in and incremental: it checks statically knowable cases and enforces declared function signatures, but it is not a complete whole-program type system. Generics and collection element types are not implemented. |
| Bytecode builds | `tell build` writes a versioned `.tbc` artifact for a documented subset. It runs on the Go VM; it is not a standalone native executable or a promise that every interpreted program can be compiled. Unsupported constructs are rejected with diagnostics. |
| Go JIT | The initial JIT only targets eligible straight-line numeric functions with explicit `number`/`decimal` signatures on Linux x86-64. Other code falls back to the normal runtime. It does not compile arbitrary Tell programs, and a speed-up should not be assumed without benchmarking. |
| Python and Node.js bridges | The host runtime and requested packages must already be installed. In the native Go runtime, each foreign call starts a separate process and exchanges JSON values; opaque objects, callbacks and persistent module state do not cross the boundary. |
| Runtime parity | The Go runtime is the primary implementation; the Python runtime is deprecated. They have separate adapters and some standard-library, edge-case and diagnostic behavior can differ. The shared conformance corpus covers important common cases, not every possible program. |
| Package commands | `tell pkg` integrates with Luna and native ecosystem package managers; it is not a universal project dependency resolver. Packages may require their own toolchains. Curated build recipes target Linux and are not a promise of package-install support on macOS, Windows, Android or Termux. |
| TellC | TellC is a separate, strongly typed dialect and C++/LLVM compiler. Its grammar and type model are not interchangeable with the Go runtime's dynamic language. Parser support does not always mean the current executable backend supports that construct; use its dedicated documentation for exact limits. |
| Tell Studio | Studio is an early Rust/GPUI single-file editor that can open, edit, save and run a Tell file. Multi-tab projects, syntax highlighting, diagnostics, undo/redo, LSP integration, debugging and project search are still future work. |
| Security | Tell is an interpreter, not a sandbox. Programs, imported modules and foreign code run with the launching user's permissions. Only execute code and package recipes you trust. |
| Resource limits | Tell function-call depth defaults to 64 and loop/range iterations default to 1,000,000; both can be configured. These limits do not cap memory use, wall-clock time inside one operation or work done by external/native calls. |

For subsystem-specific details, see [Execution Engines](docs/EXECUTION_ENGINES.md), [Typed Tell](docs/TYPED_TELL.md), [Interoperability](docs/INTEROPERABILITY.md), [Package Management](docs/PACKAGES.md), [Security](docs/SECURITY.md), [TellC](TellC/README.md) and [Tell Studio](studio/README.md).

---

## Examples worth opening

<p align="center">
  <a href="assets/demos/08-examples-worth-opening.mp4">
    <img src="assets/demos/08-examples-worth-opening.gif" alt="Visual tour of checked-in Tell examples and the concepts they demonstrate." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/08-examples-worth-opening.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


| Example | Demonstrates |
|---|---|
| [hello.tell](examples/hello.tell) | Minimal program |
| [language-core.tell](examples/language-core.tell) | Core syntax |
| [features.tell](examples/features.tell) | Functions, loops, decisions and math |
| [factorial.tell](examples/factorial.tell) | Recursion |
| [guessing_game.tell](examples/guessing_game.tell) | Interactive input |
| [sets.tell](examples/sets.tell) and [tuples.tell](examples/tuples.tell) | Collections |
| [modules.tell](examples/modules.tell) | Local modules |
| [python_interop.tell](examples/python_interop.tell) and [javascript_interop.tell](examples/javascript_interop.tell) | Foreign-language bridges |
| [native-typed.tell](native/examples/native-typed.tell) | Typed Go dialect |
| [jit-numeric.tell](native/examples/jit-numeric.tell) | JIT-eligible numeric function |

## Documentation

<p align="center">
  <a href="assets/demos/09-documentation.mp4">
    <img src="assets/demos/09-documentation.gif" alt="Layered map of the Tell language specification, runtime guides and engineering notes." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/09-documentation.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


| Guide | Description |
|---|---|
| [Language specification](docs/LANGUAGE_SPECIFICATION.md) | Grammar and portable core |
| [Typed Tell](docs/TYPED_TELL.md) | Opt-in typed dialect on the Go runtime |
| [CLI reference](docs/CLI_REFERENCE.md) | Commands, flags and REPL |
| [Execution engines](docs/EXECUTION_ENGINES.md) | Interpreter, bytecode VM and JIT |
| [Collections](docs/COLLECTIONS.md) | Collection operations and semantics |
| [Standard library](docs/STANDARD_LIBRARY.md) | Built-in modules and APIs |
| [Modules](docs/MODULES.md) | Local module imports and exports |
| [Interoperability](docs/INTEROPERABILITY.md) | Python and Node.js bridges |
| [Objects and classes](docs/OBJECTS_AND_CLASSES.md) | Implemented object model |
| [Architecture](docs/ARCHITECTURE.md) | Runtime design and boundaries |
| [Security](docs/SECURITY.md) | Execution effects and limitations |
| [Engineering audit](docs/ENGINEERING_AUDIT.md) | Verified gaps and engineering notes |

## Build and test

<p align="center">
  <a href="assets/demos/10-build-and-test.mp4">
    <img src="assets/demos/10-build-and-test.gif" alt="Animated validation flow for Go tests, vet, build and Tell source tests." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/10-build-and-test.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


Install Go 1.22 or newer to build the native runtime:

```sh
cd native
go test ./...
go vet ./...
go build -o tell ./cmd/tell
./tell ../examples/hello.tell
```

From the repository root, cross-build the six Go binaries:

```sh
./scripts/build-all.sh
```

The script uses `CGO_ENABLED=0` and writes Linux, macOS and Windows amd64/arm64 binaries, checksums, an SPDX software bill of materials and third-party notices to `releases/`.

Run the broader test suites:

```sh
# Go runtime
cd native && go test ./... && go test -race ./... && go vet ./...

# Python compatibility runtime and project tests
cd .. && python -m unittest discover -s tests -v

# Tell source-level tests
./releases/tell-linux-amd64 test examples
```

## Project status

<p align="center">
  <a href="assets/demos/11-project-status.mp4">
    <img src="assets/demos/11-project-status.gif" alt="Project maturity map showing the primary runtime and experimental components." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/11-project-status.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


Tell is actively evolving. The Go runtime is the recommended implementation for ordinary Tell programs; the typed dialect, bytecode compiler and JIT are incremental features, while TellC and Tell Studio are separate projects with their own maturity levels.

| Component | Current status |
|---|---|
| Go runtime and CLI | Primary implementation; recommended for new programs |
| Dynamic Tell | Default execution mode and broadest supported Go-runtime path |
| Typed Tell | Opt-in, incremental type checking and typed function signatures |
| `.tbc` bytecode VM | Compiles and runs a supported subset on the Go runtime |
| Go native JIT | Experimental, narrow typed-numeric subset on Linux x86-64 |
| TellC | Separate C++17/LLVM compiler for a strongly typed Tell dialect |
| Tell Studio | Early Rust/GPUI single-file desktop editor |
| Python runtime and Tk IDE | Deprecated compatibility components; new features target Go and Rust |

The project does not yet provide a full debugger, a complete language server, a universal project dependency resolver or full compiler coverage for every interpreted construct. The [engineering audit](docs/ENGINEERING_AUDIT.md) and subsystem guides track the exact gaps.

The six Go runtime binaries are provided for Linux, macOS and Windows on amd64/arm64. This build matrix is separate from package-recipe support: the curated package recipes currently target Linux. Cross-compiling a binary for a platform should not be confused with validating every feature or package workflow on that platform.

Tell is an interpreter, **not a sandbox**. Programs and foreign modules run with the permissions of the user who launches them. Do not execute untrusted code as if it were isolated; read the [security notes](docs/SECURITY.md).

## Contributing

<p align="center">
  <a href="assets/demos/12-contributing.mp4">
    <img src="assets/demos/12-contributing.gif" alt="Visual contribution workflow from issue and specification to tests and review." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/12-contributing.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


Language ideas, examples, bug reports, documentation improvements and code contributions are welcome.

1. Read the [language specification](docs/LANGUAGE_SPECIFICATION.md) before changing syntax.
2. Check the [engineering audit](docs/ENGINEERING_AUDIT.md) for known limitations.
3. Add tests for behavior changes and run the relevant Go and Python suites.
4. Keep experimental features and unsupported syntax clearly identified.

Open an [issue](https://github.com/KernelGhost-gif/Tell-Code/issues) or submit a [pull request](https://github.com/KernelGhost-gif/Tell-Code/pulls).

---

<div align="center">

**Interested in Tell?** Try an example, open an issue, or [give the project a star](https://github.com/KernelGhost-gif/Tell-Code/stargazers).

</div>

## License

<p align="center">
  <a href="assets/demos/13-license.mp4">
    <img src="assets/demos/13-license.gif" alt="MIT permissions and third-party license notices." width="100%">
  </a>
</p>
<p align="right"><sub><a href="assets/demos/13-license.mp4">Watch this animated explainer · MP4 · 1440p · 25 fps</a></sub></p>


Tell is released under the [MIT License](LICENSE).
