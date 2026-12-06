# Tell runtime benchmarks

## Run the benchmark suite

`run_benchmarks.py` measures fresh-process runtime latency, artifact build time,
and front-end checks across the native Go runtime and TellC. It uses the
checked-in workloads below and requires no third-party Python packages:

```sh
python3 benchmarks/run_benchmarks.py
python3 benchmarks/run_benchmarks.py --runs 20 --warmups 3
TELL_TELLC=/path/to/tellc python3 benchmarks/run_benchmarks.py --only tellc
python3 benchmarks/run_benchmarks.py --only shared --workload simd-unroll-wrap-go-counterpart
```

Run from the `tell/` directory or pass the script's path from elsewhere. The
script builds the Go runtime into a temporary directory when `--go` or
`TELL_GO_BIN` is not supplied; this tool build is setup and is excluded from
language compile timings. TellC is discovered in common build directories or
can be selected with `--tellc`/`TELL_TELLC`. TellC JIT is detected by running a
small probe and omitted automatically when unavailable; use `--no-tellc-jit` to
disable it explicitly. `--only shared` selects programs accepted by the Go
runtime, while `--only tellc` selects the explicitly typed TellC examples. Use
`--workload NAME` to run just one item, including the paired SIMD stress cases.

Each measured invocation launches a fresh process and uses `perf_counter` wall
time. Stdout and stderr are captured and discarded during timing so printing
costs are included without flooding the terminal. Before runtime measurements,
the script checks each program's output byte-for-byte against its expected
result. Compile measurements time Go's `.tbc` bytecode build or TellC's native
compile and link. Front-end checks are reported under their own phase because
they do not emit runnable artifacts. TellC JIT timings include parse, JIT
compilation, and execution on every launch; TellC AOT timings run a binary
built before the measured phase.

The default run writes `results-latest.json` with all individual samples,
warmups, tool and host metadata, and methodology, plus a compact
`results-latest.csv`. Use `--json-out` and `--csv-out` to choose other paths.
Summary statistics include median, mean, minimum, maximum, and sample standard
deviation. The `shared` suite measures the Go source interpreter and bytecode
VM; TellC's explicitly typed dialect is a separate suite and its timings should
not be read as an identical-source comparison. Runtime launch overhead is
included for every row, which matters most for the short print-only case.

Use `--help` for sampling, timeout, output, and executable options. The script
returns a nonzero status if a measurement fails or a workload's output differs.

Run on Apple silicon, macOS 27.3, with TellC from this checkout, Go 1.27.1,
and hyperfine 2.0.0. The Go CLI was built from commit `f9c8489`.

## Workloads

- [vectorizable.tell](vectorizable.tell): a one-million-iteration integer
  reduction (`total += 3*i + 7`) with no I/O in the loop.
- [scalar_branch.tell](scalar_branch.tell): a one-million-iteration,
  loop-carried integer recurrence with a data-dependent branch.
- [print_heavy.tell](print_heavy.tell): prints 10,000 lines.
- [mixed.tell](mixed.tell): runs both one-million-iteration compute loops and
  then prints 10,000 lines.
- [simd_loop_stress_go.tell](simd_loop_stress_go.tell): Go-runtime counterpart
  to the TellC stress kernel, with matching loops and checksums.
- [simd_loop_stress.tell](simd_loop_stress.tell): a TellC-only kernel candidate
  with a stride-one affine transform, a four-way unrolled reduction and tail,
  circular-buffer wraparound, and nested branch control flow.

The original four shared workloads use syntax accepted by TellC and the Go
runtime. The new Go counterpart and TellC SIMD stress kernel use different
collection declaration syntax but the same loop structure and expected output.
The Go loop limit is set to 1,100,000. The print-only program emits 10,000 lines;
the mixed program emits those lines plus two result lines. The historical tables
below cover only the original four shared workloads.

## Runtime results

Mean wall time across 10 runs after 2 warmups; lower is faster. Hyperfine piped
and discarded stdout, including the print-heavy output.

| Workload | TellC AOT | TellC JIT | Go bytecode VM | Go normal |
| --- | ---: | ---: | ---: | ---: |
| Vectorizable reduction | 4.24 ms | 8.14 ms | 170.63 ms | 230.50 ms |
| Scalar branch recurrence | 4.51 ms | 9.29 ms | 178.02 ms | 253.45 ms |
| 10,000 printed lines | 2.20 ms | 7.05 ms | 9.68 ms | 10.83 ms |
| Mixed compute and 10,000 lines | 7.39 ms | 12.55 ms | 350.87 ms | 490.13 ms |

TellC AOT runs the executable produced before timing. TellC JIT includes parsing
and JIT compilation on each launch. The Go runtime in this repository does not
have a native-code JIT: “Go bytecode VM” runs a prebuilt `.tbc` artifact, and
“Go normal” interprets the source file.

## Build time

Hyperfine measured 10 builds after 2 warmups for each program:

| Program | TellC AOT executable | Go bytecode artifact |
| --- | ---: | ---: |
| Vectorizable reduction | 6.54 ms | 5.49 ms |
| Mixed compute and output | 7.43 ms | 7.78 ms |

The AOT build emits a native executable; the Go build emits bytecode. These
build times are separate from the runtime table.

## Vectorization note

The `vectorizable.tell` reduction and `simd_loop_stress.tell` affine pass are
vectorization candidates, but these timings do not prove that SIMD instructions
were emitted. The TellC object path currently sends the LLVM module through the
target's object-emission pass manager without an explicit LLVM
loop-vectorization pipeline. The new stress workload also spells out a
four-element unrolled reduction, a three-element scalar tail, and a circular
buffer that wraps 63 times; its expected checksums make the path reproducible
while compiler optimization support evolves.

Raw hyperfine JSON, including individual samples, variability, peak memory, and
the commands used, is saved in `results-*.json`.
