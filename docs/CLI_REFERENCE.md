# CLI Reference

The native Go executable runs ordinary Tell programs without Python; programs that explicitly import Python modules require a Python executable for those calls. The Python runtime can be launched with `python -m tell` or through the installed `tell` entry point.

## Run and check programs

```text
tell program.tell
tell run program.tell
tell check program.tell
tell --check program.tell
tell -
```

Use `-` as the source path to read Tell source from standard input. `check` parses a program without executing it. The direct form `tell program.tell` remains supported.

## Format source

```text
tell format program.tell
tell format --check program.tell
tell format -
```

Formatting validates the source, normalizes block indentation to four spaces, and removes trailing whitespace. It preserves statement contents, comments, and punctuation. A file path is formatted in place. With `--check`, the command exits unsuccessfully when the file needs formatting. With `-`, formatted source is written to standard output.

## Run Tell source tests

```text
tell test
tell test examples
tell test examples/basic_test.tell
```

With no path, the runner discovers `*_test.tell` files recursively below the current directory. A directory argument uses the same pattern; a file argument runs that `.tell` file directly. Each file gets a fresh runtime. Use `Check that expression.` to fail a test when an expectation is false. The runner prints each file's result, includes captured program output for failures, exits `1` when a test fails, a test file cannot be read, or no test files are found, and exits `2` for an invalid path.

## Trace execution

```text
tell trace --jsonl program.tell
tell trace --jsonl --max-events 1000 program.tell
```

The command writes a versioned JSONL event stream to stdout. Events include run
boundaries, statements, program stdout, and errors. Statement and stdout events
inside loops carry stable per-run `loop_id` and one-based `iteration` metadata;
`loop_path` preserves outer-to-inner coordinates for nested loops. Statement
events include deterministic bounded fingerprints and sorted `changes` records
(`added`, `changed`, or `removed`) containing before/after binding snapshots.
Collection fingerprints inspect a bounded prefix and nesting depth so same-size
list or dictionary mutations remain visible without serializing entire object
graphs. These are debugger observations, not a security boundary or a complete
reversible machine-state log. Trace output is capped at 5,000 records by default.

Tell Studio consumes this stream for source-line lenses, the execution timeline,
and persisted run-to-run comparison. Run Rewind restores a recorded completed-run
snapshot; it does not replay or resume an in-flight machine state. See
[Trace and Rewind](TRACE_AND_REWIND.md).

## Compile and run native bytecode

```text
tell build program.tell
tell build program.tell --output build/program.tbc
tell run program.tbc
tell program.tbc
```

`build` emits a versioned, JSON-encoded stack bytecode artifact (`.tbc`) with local `.tell` dependencies embedded, so the compiled program does not need the original module files at runtime. The current compiler subset supports `Let`, `Set`, `Remember ... as this.field`, output statements, bare expressions, `If`/`Otherwise`, `While`, `Repeat`, `For each`, loop break/continue, `Try`/`If something goes wrong`, `Raise an error saying ...`, local module imports, Tell function declarations, `Give back`, recursion, named and default arguments, final variadic parameters, lexical closures, classes, constructors, instance fields and methods, single inheritance, method overrides, and compiled class annotations. Expressions use the native Pratt parser, and safe scalar literal expressions are folded at compile time. `Finally`, typed/custom exception classes, class static members, access controls, multiple inheritance, and other unsupported statements fail compilation with a line diagnostic. The VM verifies opcode references and stack heights before execution. Bytecode runs on the native Go runtime only. Execution limits apply to compiled functions and loops. This is an initial compiler/VM milestone; it is not AOT native code, a full optimization pipeline, or cross-runtime bytecode.

## Interactive shell

```text
tell repl
```

The REPL keeps variables and functions between entries, accepts multiline blocks, prints `Say` output immediately, and echoes bare expression results like Python's interactive prompt:

```text
>>> Let answer be 2 plus 2.
>>> answer
4
>>> _ plus 1
5
```

`_` contains the most recent bare expression result. Commands are `:help`, `:clear`, `:exit`, `exit`, and `quit`. The native REPL runs independently of Python.

Launch the desktop editor and shell through the Python package with `python -m tell ide`, `tell ide`, or the installed `tell-ide` script. The standalone Go executable does not include the optional desktop application. See [IDE Guide](IDE.md).

## Create a project

```text
tell new hello-world
tell init
tell init my-project
```

`new` creates a project subdirectory containing `tell.toml`, a runnable `main.tell`, and `tests/smoke_test.tell`. `init` adds the same files to the current directory, or uses the optional name in the generated manifest. Both commands refuse to replace existing project files. The manifest records the project name, initial version, and entrypoint; each project also gets an empty `Lunafile` JSON array for optional package declarations. `tell pkg` delegates package operations to the separately installed Luna executable.

## Manage packages with Luna

Tell's native CLI can delegate package operations to [Luna](https://github.com/Neonwave175/Luna). Install Luna separately and make sure its `luna` executable is available on `PATH`.

```text
tell pkg install <name> [name...]
tell pkg remove <name>
tell pkg list
tell pkg update
tell pkg sync [Lunafile]
```

With no path, `tell pkg sync` reads the current project's `Lunafile`. It is a JSON array in Luna's format; see [Package Management](PACKAGES.md) for the schema and security notes. Package operations are explicit and do not run when a Tell program is launched.

## Options

Both runtimes accept `--version`, `--types`, `--max-call-depth N`, and `--max-loop-iterations N`. Limits must be positive integers. The native help output lists the supported flags.

Both runtimes support `tell check --types program.tell` (or `tell --types program.tell`) for conservative static type and declaration checks. Known primitive and class annotations are checked when initializer or reassigned value types can be inferred; unresolved dynamic expressions remain checked at runtime. `tell build` performs the native conservative checks automatically.

The native Go CLI also accepts `--engine interp|jit|auto` when running source or
`.tbc` files. `interp` is the default. `jit` attempts native compilation on
first function call; `auto` warms functions in the interpreter before
compiling eligible typed numeric functions. The initial native backend is
Linux x86-64 only; unsupported functions and other platforms use the
interpreter. Use `--jit-threshold N` to change auto mode's default 24-call
threshold and `--jit-stats` to report compiled functions and execution
counts. See [Execution Engines](EXECUTION_ENGINES.md) for the eligible
instruction subset and fallback rules.

`tell build` is AOT compilation to portable `.tbc` bytecode. It does not
currently emit standalone native machine-code executables.

## Not implemented yet

There is no built-in package registry or dependency resolver. The optional `tell pkg` commands delegate to Luna; dependency installation is not automatic. A debugger and full language-server integration are also not included. The initial `build` command compiles only the documented native subset. `tell format` is a source formatter, not a compiler.
