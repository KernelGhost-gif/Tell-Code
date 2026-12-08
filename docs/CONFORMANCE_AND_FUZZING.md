# Conformance and differential fuzzing

The native CLI exposes one versioned process-level conformance runner and one deterministic differential fuzzer:

```sh
# Run conformance/core.json and conformance/runtime-v1.json.
./releases/tell-linux-amd64 race --conformance

# Compare 100 generated programs and minimize any engine disagreement.
./releases/tell-linux-amd64 race --fuzz --seed 20261208 --iterations 100

# Emit the complete JSON v1 report and select explicit engines.
./releases/tell-linux-amd64 race --conformance \
  --engines go-interp,go-bytecode,go-jit,tellc-aot,tellc-orc --json
```

`--tell` selects the native Go executable (otherwise the currently running `tell` binary is used). `--tellc` selects a TellC compiler; `TELL_C_COMPILER` is also recognized. TellC ORC is reported as `UNAVAILABLE` when its executable was built without `TELL_ENABLE_JIT`. A missing TellC binary is unavailable, not a language failure.

Each engine runs in a fresh child process and isolated temporary working directory. Stdout, stderr and exit code are captured independently and compared byte-for-byte. `go-bytecode` first compiles a `.tbc` artifact; `go-jit` checks bytecode compatibility before running through the native JIT; TellC AOT compiles and executes a native binary; TellC ORC first checks AOT compatibility and then runs `tellc --jit`. Timing includes process startup and the relevant compile/execute phases; it is not a steady-state benchmark.

Result statuses are:

- `PASS`: the process contract matches the corpus or, in fuzz mode, the selected baseline engine.
- `DIVERGENT`: a compatible engine produces different stdout, stderr or exit status, or fails the corpus oracle.
- `INCOMPATIBLE`: the source is outside that engine's supported compile subset or process mode.
- `UNAVAILABLE`: the executable or optional backend is missing.
- `TIMEOUT`: the per-engine deadline expired.

Fuzz source is produced from the typed arithmetic intersection of the current Go and TellC implementations. Every candidate remains subject to a successful Go-interpreter execution while the line-based delta debugger removes chunks. A minimized case is exported only after the original engine pair reproduces the disagreement again. Stdout counterexamples are appended to `conformance/core.json` using its legacy `{name, source, output}` shape, with the Go interpreter as the expected-output baseline when available. The full process evidence (including stderr and exit-only mismatches) is appended to `conformance/race-divergences-v1.json` because the legacy corpus cannot represent those fields.

The `--json` report marks legacy cases with `oracle: "stdout-only"` and runtime-v1 cases with the complete process oracle. It is a single v1 document with `mode`, `seed`, `iterations`, `verdict`, `summary`, `engines`, `cases` and `divergences`. Per-case engine results carry `status`, `expected`, `actual` and `elapsed_ms`. The fuzzer always delta-minimizes and re-verifies; no extra opt-in flag is required.
