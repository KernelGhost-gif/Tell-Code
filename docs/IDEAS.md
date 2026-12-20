# Tell-Code Ideas & Feature RFCs

This document captures new ideas for Tell-Code, separating features **implemented on this branch** from **future RFC proposals** for discussion and prioritization.

---

## Implemented in this branch

### 1. `tell explain` — Program Summary, Call Flow & Error Narrator

Tell's core motto is *"Code should explain itself."* `tell explain` extends that motto to program analysis and debugging without running arbitrary user code:

```sh
tell explain program.tell
tell explain --json program.tell
tell explain --trace run.jsonl program.tell
```

**Design goals:**
- **Static summary:** Imports (local, stdlib, Python, JS), top-level variables/constants and annotations, functions (parameters, defaults, variadic, return types, `Requires`/`Ensures` contracts, behaviors), classes (inheritance, constructor, fields, methods), call-graph edges, step-by-step plain-English walkthrough, and risk/hygiene notes (unhandled file I/O, foreign bridges, missing checks).
- **Dynamic trace narration (`--trace`):** Consumes existing v1 Glassline JSONL traces without changing `trace.go`. Reports run outcome, event count, stdout summary, hotspot lines (most frequently executed statements), and—when a run fails—a beginner-friendly **error narrative** showing the failing location, recent statements leading up to it, visible bindings, and targeted recovery hints.
- **Machine-readable contract:** `--json` emits a versioned `{ "v": 1, ... }` document for Tell Studio and editor extensions.

---

### 2. Capability Sandbox Mode (`--sandbox`)

`README.md` and `docs/SECURITY.md` note that normal Tell execution is not a sandbox. Capability flags provide opt-in, least-privilege execution for classrooms, CI runners, and shared scripts:

```sh
tell --sandbox program.tell
tell --sandbox --allow-read=./data --allow-write=./out program.tell
tell --sandbox --allow-python --timeout=2s program.tell
tell run --sandbox --allow-foreign --allow-read=. main.tell
```

**Policy contract (`tell.SandboxPolicy`):**
- **Deny by default when `--sandbox` is enabled:**
  - File reads (`Read the file`, local `.tell` module loading) require matching `--allow-read` path prefixes.
  - File writes (`Write`, `Append`) require matching `--allow-write` path prefixes.
  - Python bridge (`Use the Python library called ...`) requires `--allow-python` or `--allow-foreign`.
  - JavaScript bridge (`Use the JavaScript library called ...`) requires `--allow-js` or `--allow-foreign`.
- **Wall-clock deadline (`--timeout`):** Checked before every statement and inside loops, independent of `--sandbox`.
- **Path boundary safety:** Canonicalizes paths (resolving symlinks when existing) and compares using directory-separator boundaries so `/tmp/data` never grants access to `/tmp/data-secret`.
- **Honest enforcement boundary:** In v1, `--sandbox` applies to the native Go interpreter. Combining `--sandbox` with `.tbc` bytecode or `--engine jit` is rejected explicitly rather than silently bypassing policy. Tell remains an OS process—this is cooperative capability gating, not a kernel/seccomp container.

---

### 3. Sentence-Shaped Collection Pipelines & Comprehensions

Makes everyday collection transformations read like clear Tell sentences while keeping the grammar unambiguous and backwards-compatible.

**List comprehensions (expression form, valid anywhere an expression is expected):**
```tell
Let doubled be [x times 2 for each x in [1, 2, 3, 4]].
Let big_squares be [x times x for each x in range(10) where x is at least 5].
```

**Sentence-shaped pipelines (statement form):**
```tell
Take scores,
  keep where item is at least 10,
  transform each to item times 2,
  sort,
  and save as result.
```

Single-line form:
```tell
Take scores, keep where item is at least 10, transform each to item times 2, sort descending, take first 3, and save as top.
Take names, unique, sort, join with ", ", and say it.
Take prices, sum, and give it back.
```

**Supported pipeline stages:**
- `keep where <cond>` / `keep <name> where <cond>` (filter)
- `keep using <fn>` (predicate function)
- `transform each to <expr>` / `transform <name> to <expr>` / `map each to <expr>` (map)
- `apply <fn>` (single-arg callable map)
- `sort` / `sort descending`
- `reverse`
- `unique` (order-preserving deduplication)
- `take first <n>` / `skip first <n>`
- Terminal reductions: `sum`, `average`, `count`, `min`, `max`, `first`, `last`, `join with <sep>`
- Terminal outputs: `and save as <var>`, `and put in <var>`, `and say it`, `and give it back`

---

### 4. Standalone `tell lint` & `tell lsp` for the Primary Go Runtime

Previously only `TellC` shipped an LSP server, leaving the primary Go runtime without built-in editor diagnostics, hover, or formatting over LSP.

**`tell lint [--json] [--strict] <file-or-dir>`:**
| Rule | Severity | Description |
| --- | --- | --- |
| `TELL001` | error | Syntax / parse failure |
| `TELL002` | error | Conservative static type error (`tell.Analyze`) |
| `TELL003` | warning | Unused variable or parameter (ignores `_`-prefixed names) |
| `TELL004` | warning | Variable shadowed inside a nested function/block |
| `TELL005` | warning | Empty block body (`if`, `while`, `repeat`, `for`, `function`, `try`) |
| `TELL006` | warning | Unreachable statement after `Give back`, `Raise`, `break`, or `continue` |
| `TELL007` | warning | Duplicate function or class declaration in the same scope |
| `TELL008` | info | Foreign library import without alias or relying on dynamic bridge |
| `TELL009` | info | Formatting drift detected by `tell.Format` |
| `TELL010` | info | Function body exceeds 40 statements |

**`tell lsp` (stdio JSON-RPC 2.0):**
- `textDocument/publishDiagnostics` (powered by `tell.Lint`)
- `textDocument/completion` (Tell keywords, built-ins, document symbols, and foreign `alias.` X-Ray exports)
- `textDocument/hover` (signatures, `Requires`/`Ensures` contracts, return types, built-in docs, X-Ray metadata)
- `textDocument/documentSymbol` (functions, classes, constructors, methods, top-level bindings)
- `textDocument/definition` (same-document jump to declaration)
- `textDocument/formatting` (powered by `tell.Format`)

---

### 5. Function Contracts (`Requires` / `Ensures`) & Runnable `Example:` Doctests

Builds directly on `Check that` and living `Shape` contracts to make invariants executable documentation:

```tell
To divide_safely(a, b):
    Requires b is not equal to 0 saying "cannot divide by zero".
    Ensures result times b is equal to a.
    Give back a divided by b.
End function.
```

- `Requires <cond> [saying <msg>].` executes after parameter binding, defaults, and parameter type checks, before the function body.
- `Ensures <cond> [saying <msg>].` runs on every return path (including implicit fallthrough) with `result` bound to the return value.
- Contract failures report a `ContractError` with source location and clear precondition/postcondition wording.

**Runnable doctests:**
```tell
# Example:
#   Let result be divide_safely(10, 2).
#   Say result.
# Expect: 5
```

Run with:
```sh
tell test --doctests examples
tell test --doctests path/to/file.tell
```

Doctests live inside ordinary `#` comments, so they remain 100% compatible with existing parsers, formatters, bytecode compilation, and the Python compatibility runtime.

---

## Future RFC Backlog (Not Yet Implemented)

| Priority | Idea | Summary |
| --- | --- | --- |
| P1 | **Pattern Matching (`Match` / `When`)** | Exhaustive value and structural matching on numbers, text, tuples, lists, dictionaries, and class instances (e.g., `Match status: When "ok": ... Otherwise: ... End match.`). |
| P1 | **Unified Source-Spanned AST** | Complete the 0.4 modernization plan so parser, formatter, linter, `explain`, LSP, bytecode compiler, and interpreter share one immutable AST package. |
| P1 | **Bytecode VM Support for Pipelines, Comprehensions & Contracts** | Lower `comprehensionExpression`, `pipelineStatement`, `Requires`, and `Ensures` into `.tbc` bytecode instructions with verifier checks. |
| P2 | **Algebraic Data Types / Enums** | Named variants with optional payloads (`Define a choice called Result with Ok(value) or Error(message).`) integrated with `Match`. |
| P2 | **Lazy Generators (`Yield`)** | Streaming iteration without materializing large intermediate lists (`Give next item.` / `For each x in stream:`). |
| P2 | **Capability-Scoped Luna Packages** | Declare required permissions (`read`, `write`, `python`, `js`, `net`) in `tell.toml` / `Lunafile` so `tell pkg` and `tell --sandbox` share one manifest. |
| P2 | **Tell-to-WASM Playground Target** | Compile a pure Go/Tell subset to WebAssembly for zero-install browser tutorials, interactive docs, and live `tell explain` cards. |
| P3 | **Structured Concurrency (`In parallel:` / `Channel`)** | Safe, bounded task groups with cancellation and deadline propagation tied to `--timeout`. |
| P3 | **Differential Property Testing (`Check for all`)** | Connect `tell test` to the deterministic generator inside `tell race` to fuzz user-defined functions against their `Requires`/`Ensures` contracts. |
| P3 | **Interactive Step Debugger (DAP)** | Pair Glassline tracing with a Debug Adapter Protocol server so Tell Studio and VS Code can set breakpoints, inspect locals, and compare runs. |
