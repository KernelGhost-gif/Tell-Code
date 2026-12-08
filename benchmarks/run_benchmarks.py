#!/usr/bin/env python3
"""Compare Tell front-end, artifact-build, and runtime costs.

The suite deliberately keeps the two supported Tell dialects in separate
workload groups. ``shared`` programs use syntax accepted by the native Go
runtime; ``tellc`` programs use TellC's explicitly typed dialect. Results from
different groups therefore describe implementations, not identical programs.

Examples (from any working directory)::

    python3 tell/benchmarks/run_benchmarks.py
    python3 tell/benchmarks/run_benchmarks.py --warmups 3 --runs 15
    TELL_TELLC=/path/to/tellc python3 tell/benchmarks/run_benchmarks.py \
        --only tellc --json-out /tmp/tell-results.json

The script has no third-party Python dependencies. It keeps stdout out of the
timed path, validates each workload before collecting measurements, reports
median/minimum/mean/stdev, records every sample, and writes JSON and CSV files.
"""

from __future__ import annotations

import argparse
import csv
import json
import os
import platform
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from pathlib import Path
from typing import Callable, Iterable, Sequence


SCRIPT = Path(__file__).resolve()
TELL_ROOT = SCRIPT.parents[1]
BENCHMARK_DIR = SCRIPT.parent


@dataclass(frozen=True)
class Workload:
    name: str
    family: str
    source: Path
    description: str
    expected_output: str
    max_loop_iterations: int = 1_100_000


@dataclass
class Measurement:
    phase: str
    runtime: str
    workload: str
    family: str
    samples_seconds: list[float]
    warmup_samples_seconds: list[float]
    median_seconds: float
    mean_seconds: float
    minimum_seconds: float
    maximum_seconds: float
    stdev_seconds: float
    status: str = "ok"
    note: str = ""


class BenchmarkError(RuntimeError):
    pass


def workloads() -> list[Workload]:
    """Return the checked-in programs and their output contracts."""
    return [
        Workload(
            "vectorizable-reduction", "shared", BENCHMARK_DIR / "vectorizable.tell",
            "One million iterations with a simple integer reduction.",
            "1500005500000\n",
        ),
        Workload(
            "scalar-branch", "shared", BENCHMARK_DIR / "scalar_branch.tell",
            "One million loop-carried updates with a data-dependent branch.",
            "398803\n",
        ),
        Workload(
            "print-heavy", "shared", BENCHMARK_DIR / "print_heavy.tell",
            "Ten thousand short output lines.",
            "benchmark line\n" * 10_000,
        ),
        Workload(
            "mixed", "shared", BENCHMARK_DIR / "mixed.tell",
            "Reduction, branch recurrence, and ten thousand output lines.",
            "1500005500000\n398803\n" + "benchmark line\n" * 10_000,
        ),
        Workload(
            "simd-unroll-wrap-go-counterpart", "shared",
            BENCHMARK_DIR / "simd_loop_stress_go.tell",
            "Go-compatible counterpart to the TellC SIMD/unroll/wrap stress kernel.",
            "unrolled checksum: 402890782\n"
            "ring checksum: 402890782\n"
            "ring wraps: 63\n"
            "phase wraps: 51\n"
            "ring boundaries: 1554784, 1592224, 1543248\n",
        ),
        Workload(
            "recursive-functions", "tellc", TELL_ROOT / "TellC/examples/factorial.tell",
            "Recursive typed function calls and integer multiplication.",
            "120\n",
        ),
        Workload(
            "objects-and-methods", "tellc", TELL_ROOT / "TellC/examples/objects.tell",
            "Typed object construction, private fields, methods, and booleans.",
            "true\nfalse\n",
        ),
        Workload(
            "simd-unroll-wrap-stress", "tellc", BENCHMARK_DIR / "simd_loop_stress.tell",
            "Stride-one affine vectorization candidate, four-way unrolled reduction, "
            "tail loop, circular-buffer wraparound, and nested branch control flow.",
            "unrolled checksum: 402890782\n"
            "ring checksum: 402890782\n"
            "ring wraps: 63\n"
            "phase wraps: 51\n"
            "ring boundaries: 1554784, 1592224, 1543248\n",
        ),
    ]


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Measure Tell compile/build latency and runtime throughput.",
        formatter_class=argparse.ArgumentDefaultsHelpFormatter,
    )
    parser.add_argument("--runs", type=positive_int, default=10,
                        help="measured samples per phase and workload")
    parser.add_argument("--warmups", type=nonnegative_int, default=2,
                        help="discarded warmup samples before each measurement")
    parser.add_argument("--only", choices=("all", "shared", "tellc"), default="all",
                        help="restrict the workload dialect family")
    parser.add_argument("--workload", choices=[item.name for item in workloads()],
                        help="measure only one named workload")
    parser.add_argument("--timeout", type=positive_float, default=120.0,
                        help="maximum seconds allowed for one process invocation")
    parser.add_argument("--keep-output", action="store_true",
                        help="show benchmark stdout/stderr instead of suppressing it")
    parser.add_argument("--json-out", type=Path,
                        help="write the full run record (default: benchmarks/results-latest.json)")
    parser.add_argument("--csv-out", type=Path,
                        help="write the summary table (default: benchmarks/results-latest.csv)")
    parser.add_argument("--go", dest="go_bin", default=os.environ.get("TELL_GO_BIN", ""),
                        help="prebuilt native Go Tell executable; otherwise build one outside timing")
    parser.add_argument("--tellc", default=os.environ.get("TELL_TELLC", ""),
                        help="TellC executable (also detected in common build directories)")
    parser.add_argument("--no-tellc-jit", action="store_true",
                        help="omit TellC JIT measurements, useful for static Linux TellC builds")
    parser.add_argument("--no-verify", action="store_true",
                        help="skip exact output checks before timing")
    parser.add_argument("--quiet", action="store_true", help="print only final summaries")
    return parser.parse_args()


def positive_int(value: str) -> int:
    number = int(value)
    if number < 1:
        raise argparse.ArgumentTypeError("must be at least 1")
    return number


def nonnegative_int(value: str) -> int:
    number = int(value)
    if number < 0:
        raise argparse.ArgumentTypeError("must be zero or greater")
    return number


def positive_float(value: str) -> float:
    number = float(value)
    if number <= 0:
        raise argparse.ArgumentTypeError("must be greater than 0")
    return number


def command_version(command: Sequence[str], cwd: Path | None = None) -> str:
    try:
        result = subprocess.run(command, cwd=cwd, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, text=True, timeout=10,
                                check=False)
        return result.stdout.strip().splitlines()[0] if result.stdout.strip() else "unknown"
    except (OSError, subprocess.TimeoutExpired):
        return "unavailable"


def find_tellc(configured: str) -> Path | None:
    candidates = [configured] if configured else []
    candidates.extend([
        TELL_ROOT / "build/tellc-macos-arm64/tellc/tellc",
        TELL_ROOT / "build/tellc-linux/tellc-linux-x86_64",
        TELL_ROOT / "build/tellc-linux/tellc-linux-aarch64",
        TELL_ROOT / "build/tellc/tellc",
        TELL_ROOT / "TellC/build/tellc",
    ])
    for candidate in candidates:
        if candidate:
            path = Path(candidate).expanduser()
            if path.is_file() and os.access(path, os.X_OK):
                return path.resolve()
            located = shutil.which(str(candidate))
            if located:
                return Path(located).resolve()
    return None


def runtime_environment() -> dict[str, str]:
    return os.environ.copy()


def run_process(
    command: Sequence[str], *, cwd: Path, env: dict[str, str], timeout: float,
    keep_output: bool,
) -> tuple[float, subprocess.CompletedProcess[str]]:
    started = time.perf_counter()
    try:
        result = subprocess.run(
            list(map(str, command)), cwd=cwd, env=env,
            stdout=None if keep_output else subprocess.PIPE,
            stderr=None if keep_output else subprocess.PIPE,
            text=True, timeout=timeout, check=False,
        )
    except subprocess.TimeoutExpired as exc:
        raise BenchmarkError(f"command timed out after {timeout:g}s: {format_command(command)}") from exc
    except OSError as exc:
        raise BenchmarkError(f"could not start {format_command(command)}: {exc}") from exc
    return time.perf_counter() - started, result


def format_command(command: Sequence[str]) -> str:
    return " ".join(map(str, command))


def ensure_success(command: Sequence[str], result: subprocess.CompletedProcess[str]) -> None:
    if result.returncode != 0:
        output = "\n".join(part for part in (result.stdout, result.stderr) if part)
        raise BenchmarkError(
            f"command exited {result.returncode}: {format_command(command)}"
            + (f"\n{output[-4000:]}" if output else "")
        )


def build_go_runtime(requested: str, temp_dir: Path, env: dict[str, str], timeout: float,
                     keep_output: bool) -> tuple[Path, str]:
    if requested:
        binary = Path(requested).expanduser()
        if not binary.is_file() or not os.access(binary, os.X_OK):
            located = shutil.which(requested)
            if not located:
                raise BenchmarkError(f"Go Tell executable is not executable or not found: {requested}")
            binary = Path(located)
        return binary.resolve(), "prebuilt"
    go = shutil.which("go")
    if not go:
        raise BenchmarkError("Go is unavailable; set --go or TELL_GO_BIN to a Tell Go runtime executable")
    binary = temp_dir / ("tell-native.exe" if os.name == "nt" else "tell-native")
    command = [go, "build", "-o", str(binary), "./cmd/tell"]
    _, result = run_process(command, cwd=TELL_ROOT / "native", env=env,
                            timeout=timeout, keep_output=keep_output)
    ensure_success(command, result)
    return binary, "built before benchmark timing"


def make_runtime_command(runtime: str, workload: Workload, artifact: Path | None,
                         go_bin: Path, tellc: Path | None, jit_enabled: bool) -> list[str] | None:
    if runtime == "Go source interpreter" and workload.family == "shared":
        return [str(go_bin), "--max-loop-iterations", str(workload.max_loop_iterations),
                str(workload.source)]
    if runtime == "Go bytecode VM" and workload.family == "shared" and artifact:
        return [str(go_bin), "--max-loop-iterations", str(workload.max_loop_iterations),
                str(artifact)]
    if runtime == "TellC AOT executable" and workload.family == "tellc" and artifact:
        return [str(artifact)]
    if runtime == "TellC JIT (compile + run)" and workload.family == "tellc" and tellc and jit_enabled:
        return [str(tellc), "--jit", str(workload.source)]
    return None


def measure(
    *, phase: str, runtime: str, workload: Workload, command: Sequence[str],
    runs: int, warmups: int, timeout: float, env: dict[str, str], keep_output: bool,
    expected_output: str | None = None,
) -> Measurement:
    warmup_times: list[float] = []
    samples: list[float] = []
    for index in range(warmups + runs):
        elapsed, result = run_process(command, cwd=TELL_ROOT, env=env,
                                      timeout=timeout, keep_output=keep_output)
        ensure_success(command, result)
        if expected_output is not None and not keep_output and result.stdout != expected_output:
            raise BenchmarkError(
                f"output mismatch for {runtime} / {workload.name}; expected and actual output differ"
            )
        if index < warmups:
            warmup_times.append(elapsed)
        else:
            samples.append(elapsed)
    return Measurement(
        phase=phase, runtime=runtime, workload=workload.name, family=workload.family,
        samples_seconds=samples, warmup_samples_seconds=warmup_times,
        median_seconds=statistics.median(samples), mean_seconds=statistics.mean(samples),
        minimum_seconds=min(samples), maximum_seconds=max(samples),
        stdev_seconds=statistics.stdev(samples) if len(samples) > 1 else 0.0,
    )


def print_progress(message: str, quiet: bool) -> None:
    if not quiet:
        print(message, flush=True)


def summarize(measurements: Iterable[Measurement]) -> None:
    rows = list(measurements)
    if not rows:
        print("No measurements collected.")
        return
    print("\nMedian wall-clock time (ms; lower is faster)")
    print(f"{'Phase':<24} {'Runtime':<28} {'Workload':<25} {'Median':>11} {'Min':>11} {'Std dev':>11}")
    print("-" * 116)
    for item in rows:
        print(f"{item.phase:<24} {item.runtime:<28} {item.workload:<25}"
              f" {item.median_seconds * 1000:>10.3f} {item.minimum_seconds * 1000:>10.3f}"
              f" {item.stdev_seconds * 1000:>10.3f}")


def write_json(path: Path, record: dict[str, object]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(record, indent=2, sort_keys=True) + "\n", encoding="utf-8")


def write_csv(path: Path, measurements: Sequence[Measurement]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fields = list(Measurement.__dataclass_fields__)
    with path.open("w", newline="", encoding="utf-8") as output:
        writer = csv.DictWriter(output, fieldnames=fields)
        writer.writeheader()
        for item in measurements:
            row = asdict(item)
            row["samples_seconds"] = json.dumps(row["samples_seconds"])
            row["warmup_samples_seconds"] = json.dumps(row["warmup_samples_seconds"])
            writer.writerow(row)


def main() -> int:
    args = parse_args()
    if args.keep_output:
        print("Warning: output is visible and pipe handling is omitted from timed process runs.")
    selected = [workload for workload in workloads()
                if args.only == "all" or workload.family == args.only]
    if args.workload:
        selected = [workload for workload in selected if workload.name == args.workload]
        if not selected:
            raise BenchmarkError(f"workload {args.workload!r} does not belong to --only {args.only!r}")
    for workload in selected:
        if not workload.source.is_file():
            raise BenchmarkError(f"required benchmark source is missing: {workload.source}")

    tellc = find_tellc(args.tellc)
    tellc_jit = False
    tellc_version = "unavailable"
    if tellc:
        tellc_version = command_version([str(tellc), "--llvm-version"])
        if not args.no_tellc_jit:
            try:
                probe = subprocess.run(
                    [str(tellc), "--jit", str(TELL_ROOT / "TellC/examples/factorial.tell")],
                    cwd=TELL_ROOT, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                    text=True, timeout=args.timeout, check=False,
                )
                tellc_jit = probe.returncode == 0 and probe.stdout == "120\n"
            except (OSError, subprocess.TimeoutExpired):
                tellc_jit = False
    elif args.only in ("all", "tellc"):
        print("TellC not found; TellC workloads will be reported as skipped.")

    with tempfile.TemporaryDirectory(prefix="tell-bench-") as temporary:
        temp_dir = Path(temporary)
        env = runtime_environment()
        if any(workload.family == "shared" for workload in selected):
            go_bin, go_setup = build_go_runtime(args.go_bin, temp_dir, env,
                                                args.timeout, args.keep_output)
        else:
            go_bin, go_setup = Path("tell-native-not-used"), "not needed for TellC-only suite"
        print_progress(f"Go runtime: {go_bin} ({go_setup})", args.quiet)
        print_progress(f"TellC: {tellc or 'not found'} ({tellc_version}; JIT {'available' if tellc_jit else 'unavailable'})",
                       args.quiet)

        measurements: list[Measurement] = []
        errors: list[str] = []
        for workload in selected:
            print_progress(f"\n[{workload.family}] {workload.name}: {workload.description}", args.quiet)
            artifact_dir = temp_dir / workload.name
            artifact_dir.mkdir()
            bytecode = artifact_dir / "program.tbc"
            executable = artifact_dir / ("program.exe" if os.name == "nt" else "program")

            # For the shared language, .tbc construction is the native compiler's
            # artifact-build measurement. TellC emits a machine-code executable.
            compile_jobs: list[tuple[str, list[str]]] = []
            if workload.family == "shared":
                compile_jobs.append(("Go bytecode build", [str(go_bin), "build", str(workload.source),
                                                            "--output", str(bytecode)]))
            elif tellc:
                compile_jobs.append(("TellC AOT compile + link", [str(tellc), str(workload.source),
                                                                  "-o", str(executable)]))

            for runtime_name, build_command in compile_jobs:
                try:
                    measurement = measure(
                        phase="compile", runtime=runtime_name, workload=workload,
                        command=build_command, runs=args.runs, warmups=args.warmups,
                        timeout=args.timeout, env=env, keep_output=args.keep_output,
                    )
                    measurements.append(measurement)
                    print_progress(f"  {runtime_name}: {measurement.median_seconds * 1000:.3f} ms median",
                                   args.quiet)
                except BenchmarkError as exc:
                    errors.append(f"{workload.name} / {runtime_name}: {exc}")
                    print_progress(f"  skipped {runtime_name}: {exc}", args.quiet)

            # Rebuild once after timed compile samples: the last sampled output is
            # valid too, but this explicit setup keeps the runtime phase clear.
            artifacts: dict[str, Path] = {}
            if workload.family == "shared":
                build = [str(go_bin), "build", str(workload.source), "--output", str(bytecode)]
                _, result = run_process(build, cwd=TELL_ROOT, env=env,
                                        timeout=args.timeout, keep_output=args.keep_output)
                if result.returncode == 0:
                    artifacts["Go bytecode VM"] = bytecode
            elif tellc:
                build = [str(tellc), str(workload.source), "-o", str(executable)]
                _, result = run_process(build, cwd=TELL_ROOT, env=env,
                                        timeout=args.timeout, keep_output=args.keep_output)
                if result.returncode == 0 and executable.is_file():
                    executable.chmod(executable.stat().st_mode | 0o111)
                    artifacts["TellC AOT executable"] = executable

            runtimes = ["Go source interpreter", "Go bytecode VM", "TellC AOT executable",
                        "TellC JIT (compile + run)"]
            for runtime_name in runtimes:
                if runtime_name.startswith("TellC") and not tellc:
                    continue
                command = make_runtime_command(runtime_name, workload, artifacts.get(runtime_name),
                                               go_bin, tellc, tellc_jit)
                if command is None:
                    continue
                try:
                    measurement = measure(
                        phase="runtime", runtime=runtime_name, workload=workload,
                        command=command, runs=args.runs, warmups=args.warmups,
                        timeout=args.timeout, env=env, keep_output=args.keep_output,
                        expected_output=None if args.no_verify else workload.expected_output,
                    )
                    measurements.append(measurement)
                    print_progress(f"  {runtime_name}: {measurement.median_seconds * 1000:.3f} ms median",
                                   args.quiet)
                except BenchmarkError as exc:
                    errors.append(f"{workload.name} / {runtime_name}: {exc}")
                    print_progress(f"  skipped {runtime_name}: {exc}", args.quiet)

            # Parsing/type checking is labeled separately because it does not
            # emit a runnable artifact and should not be confused with build time.
            if workload.family == "shared":
                check_jobs = [("Go front-end check", [str(go_bin), "check", str(workload.source)])]
            elif tellc:
                check_jobs = [("TellC front-end check", [str(tellc), "--check-stdin"])]
            else:
                check_jobs = []
            for check_name, check_command in check_jobs:
                if check_name == "TellC front-end check":
                    source_data = workload.source.read_bytes()
                    check_started = time.perf_counter()
                    check = subprocess.run(check_command, input=source_data, cwd=TELL_ROOT,
                                           env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                           timeout=args.timeout, check=False)
                    elapsed = time.perf_counter() - check_started
                    if check.returncode != 0:
                        continue
                    check_measurement = Measurement(
                        phase="front-end check", runtime=check_name, workload=workload.name,
                        family=workload.family, samples_seconds=[elapsed],
                        warmup_samples_seconds=[], median_seconds=elapsed, mean_seconds=elapsed,
                        minimum_seconds=elapsed, maximum_seconds=elapsed, stdev_seconds=0.0,
                        note="single stdin check; excluded from artifact compile comparison",
                    )
                    measurements.append(check_measurement)
                    continue
                try:
                    measurement = measure(
                        phase="front-end check", runtime=check_name, workload=workload,
                        command=check_command, runs=args.runs, warmups=args.warmups,
                        timeout=args.timeout, env=env, keep_output=args.keep_output,
                    )
                    measurements.append(measurement)
                except BenchmarkError as exc:
                    errors.append(f"{workload.name} / {check_name}: {exc}")

        summarize(measurements)
        json_path = args.json_out or BENCHMARK_DIR / "results-latest.json"
        csv_path = args.csv_out or BENCHMARK_DIR / "results-latest.csv"
        record: dict[str, object] = {
            "schema_version": 1,
            "created_at_utc": datetime.now(timezone.utc).isoformat(),
            "host": {"system": platform.system(), "release": platform.release(),
                     "machine": platform.machine(), "processor": platform.processor(),
                     "python": platform.python_version()},
            "configuration": {"runs": args.runs, "warmups": args.warmups,
                              "timeout_seconds": args.timeout, "workload_family": args.only,
                              "output_suppressed": not args.keep_output},
            "tools": {"go_runtime": str(go_bin), "go_setup": go_setup,
                      "tellc": str(tellc) if tellc else None,
                      "tellc_version": tellc_version, "tellc_jit_available": tellc_jit},
            "methodology": {
                "timer": "time.perf_counter wall clock around fresh subprocess launch and exit",
                "runtime": "includes process startup; AOT/bytecode artifacts are built before timing",
                "tellc_jit": "includes parsing, JIT compilation, and program execution per launch",
                "compile": "Go build emits .tbc; TellC AOT compile includes native link",
                "front_end_check": "parser/type-check latency, recorded separately from artifact build",
                "output": "stdout/stderr captured and discarded unless --keep-output is selected",
                "comparability": "shared workloads measure Go; TellC typed workloads are a separate dialect group",
            },
            "workloads": [{"name": item.name, "family": item.family,
                           "source": str(item.source.relative_to(TELL_ROOT)),
                           "description": item.description,
                           "source_bytes": item.source.stat().st_size}
                          for item in selected],
            "measurements": [asdict(item) for item in measurements],
            "errors": errors,
        }
        write_json(json_path, record)
        write_csv(csv_path, measurements)
        print(f"\nJSON: {json_path}")
        print(f"CSV:  {csv_path}")
        if errors:
            print(f"Completed with {len(errors)} skipped or failed measurement(s). See errors in JSON.")
            return 1
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except BenchmarkError as error:
        print(f"benchmark error: {error}", file=sys.stderr)
        raise SystemExit(2)
