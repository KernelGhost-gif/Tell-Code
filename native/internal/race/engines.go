package race

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func runCase(options Options, test TestCase, compareExpected bool) CaseResult {
	caseResult := CaseResult{Name: test.Name, Source: test.SourceCode, Engines: make([]EngineResult, 0, len(options.Engines))}
	if test.StdoutOnly { caseResult.Oracle = "stdout-only" }
	if caseResult.Source == "" {
		caseResult.Source = test.Source
	}
	expected := Expected{Stdout: test.ExpectedStdout, Stderr: test.ExpectedStderr, ExitCode: test.ExpectedExitCode}
	for _, engine := range options.Engines {
		result := executeEngine(options, engine, test)
		result.Expected = expected
		if result.Status == StatusPass && compareExpected {
			mismatch := result.Actual.Stdout != expected.Stdout
			if !test.StdoutOnly {
				mismatch = mismatch || result.Actual.Stderr != expected.Stderr || result.Actual.ExitCode != expected.ExitCode
			}
			if mismatch {
				result.Status = StatusDivergent
				if test.StdoutOnly {
					result.Reason = "expected stdout mismatch"
				} else {
					result.Reason = mismatchReason(expected, result.Actual)
				}
			}
		}
		caseResult.Engines = append(caseResult.Engines, result)
	}
	markPairwiseDivergences(&caseResult)
	for _, result := range caseResult.Engines {
		if result.Status == StatusDivergent || result.Status == StatusTimeout {
			caseResult.Divergent = true
		}
	}
	return caseResult
}

func markPairwiseDivergences(result *CaseResult) {
	for i := range result.Engines {
		for j := i + 1; j < len(result.Engines); j++ {
			left, right := result.Engines[i], result.Engines[j]
			if comparable(left) && comparable(right) && resultsDiffer(left, right) {
				result.Divergent = true
				result.Engines[i].Status = StatusDivergent
				result.Engines[j].Status = StatusDivergent
			}
		}
	}
}

func executeEngine(options Options, engine EngineName, test TestCase) EngineResult {
	started := time.Now()
	result := EngineResult{Name: engine, Status: StatusUnavailable}
	workdir, err := os.MkdirTemp("", "tell-race-")
	if err != nil {
		result.Reason = err.Error()
		result.ElapsedMS = time.Since(started).Milliseconds()
		return result
	}
	defer os.RemoveAll(workdir)
	filename := test.Filename
	if filename == "" {
		filename = "program.tell"
	}
	if err := writeFixture(workdir, filename, test.SourceCode); err != nil {
		result.Status, result.Reason = StatusIncompatible, err.Error()
		return result
	}
	for name, content := range test.Files {
		if err := writeFixture(workdir, name, content); err != nil {
			result.Status, result.Reason = StatusIncompatible, err.Error()
			return result
		}
	}
	timeout := options.Timeout
	if test.TimeoutSeconds > 0 {
		timeout = time.Duration(test.TimeoutSeconds) * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	stdin := test.Stdin
	limits := []string{}
	if test.MaxCallDepth > 0 {
		limits = append(limits, "--max-call-depth", fmt.Sprint(test.MaxCallDepth))
	}
	if test.MaxLoopIterations > 0 {
		limits = append(limits, "--max-loop-iterations", fmt.Sprint(test.MaxLoopIterations))
	}
	var run processResult
	switch engine {
	case GoInterp:
		tell := resolveTell(options.TellPath)
		if tell == "" {
			run.unavail, run.reason = true, "native Tell executable not found"
			break
		}
		args := append([]string{}, limits...)
		if test.TypeCheck {
			args = append(args, "check", "--types", filename)
		} else {
			args = append(args, "--engine", "interp", filename)
		}
		run = process(ctx, tell, args, workdir, stdin)
	case GoBytecode:
		if test.TypeCheck {
			run.incompat, run.reason = true, "bytecode engine does not provide the static --types check process mode"
			break
		}
		tell := resolveTell(options.TellPath)
		if tell == "" {
			run.unavail, run.reason = true, "native Tell executable not found"
			break
		}
		artifact := filepath.Join(workdir, "program.tbc")
		buildArgs := append([]string{"build", "--output", artifact}, limits...)
		buildArgs = append(buildArgs, filename)
		compiled := process(ctx, tell, buildArgs, workdir, "")
		if compiled.launchErr != nil {
			run.unavail, run.reason = true, compiled.launchErr.Error()
		} else if compiled.timedOut {
			run.timedOut, run.reason = true, "bytecode compilation timed out"
		} else if compiled.actual.ExitCode != 0 {
			run = classifyCompileFailure(compiled, Expected{Stdout: test.ExpectedStdout, Stderr: test.ExpectedStderr, ExitCode: test.ExpectedExitCode})
		} else {
			run = process(ctx, tell, append(append([]string{}, limits...), "--engine", "interp", artifact), workdir, stdin)
		}
	case GoJIT:
		if test.TypeCheck {
			run.incompat, run.reason = true, "JIT engine does not provide the static --types check process mode"
			break
		}
		tell := resolveTell(options.TellPath)
		if tell == "" {
			run.unavail, run.reason = true, "native Tell executable not found"
			break
		}
		// Compile separately so a source outside the bytecode/JIT subset is not
		// mistaken for a semantic runtime divergence.
		artifact := filepath.Join(workdir, "jit-probe.tbc")
		buildArgs := append([]string{"build", "--output", artifact}, limits...)
		buildArgs = append(buildArgs, filename)
		compiled := process(ctx, tell, buildArgs, workdir, "")
		if compiled.launchErr != nil {
			run.unavail, run.reason = true, compiled.launchErr.Error()
		} else if compiled.timedOut {
			run.timedOut, run.reason = true, "JIT compatibility compilation timed out"
		} else if compiled.actual.ExitCode != 0 {
			run = classifyCompileFailure(compiled, Expected{Stdout: test.ExpectedStdout, Stderr: test.ExpectedStderr, ExitCode: test.ExpectedExitCode})
		} else {
			args := append([]string{}, limits...)
			args = append(args, "--engine", "jit", filename)
			run = process(ctx, tell, args, workdir, stdin)
			if !run.timedOut && run.actual.ExitCode != 0 && strings.Contains(strings.ToLower(run.actual.Stderr), "native jit is unavailable") {
				run.unavail = true
				run.reason = strings.TrimSpace(run.actual.Stderr)
			}
		}
	case TellCAOT:
		if test.TypeCheck {
			run.incompat, run.reason = true, "TellC does not expose the Go runtime check --types process contract"
			break
		}
		compiler := resolveTellC(options.TellCPath)
		if compiler == "" {
			run.unavail, run.reason = true, "TellC compiler not found"
			break
		}
		binary := filepath.Join(workdir, executableName())
		compiled := process(ctx, compiler, []string{filename, "-o", binary}, workdir, "")
		if compiled.launchErr != nil {
			run.unavail, run.reason = true, compiled.launchErr.Error()
		} else if compiled.timedOut {
			run.timedOut, run.reason = true, "TellC AOT compilation timed out"
		} else if compiled.actual.ExitCode != 0 {
			run = classifyCompileFailure(compiled, Expected{Stdout: test.ExpectedStdout, Stderr: test.ExpectedStderr, ExitCode: test.ExpectedExitCode})
		} else {
			run = process(ctx, binary, nil, workdir, stdin)
		}
	case TellCORC:
		if test.TypeCheck {
			run.incompat, run.reason = true, "TellC does not expose the Go runtime check --types process contract"
			break
		}
		compiler := resolveTellC(options.TellCPath)
		if compiler == "" {
			run.unavail, run.reason = true, "TellC compiler not found"
			break
		}
		// A successful AOT compile proves that a later ORC error is not merely
		// rejection of Tell syntax outside TellC's implemented backend subset.
		probe := filepath.Join(workdir, executableName())
		compiled := process(ctx, compiler, []string{filename, "-o", probe}, workdir, "")
		if compiled.launchErr != nil {
			run.unavail, run.reason = true, compiled.launchErr.Error()
		} else if compiled.timedOut {
			run.timedOut, run.reason = true, "TellC ORC compatibility compilation timed out"
		} else if compiled.actual.ExitCode != 0 {
			run = classifyCompileFailure(compiled, Expected{Stdout: test.ExpectedStdout, Stderr: test.ExpectedStderr, ExitCode: test.ExpectedExitCode})
		} else {
			run = process(ctx, compiler, []string{"--jit", filename}, workdir, stdin)
			if !run.timedOut && run.actual.ExitCode != 0 && strings.Contains(strings.ToLower(run.actual.Stderr), "--jit is unavailable") {
				run.unavail = true
				run.reason = strings.TrimSpace(run.actual.Stderr)
			}
		}
	default:
		run.unavail, run.reason = true, "unknown engine"
	}
	result.Actual = run.actual
	result.ElapsedMS = time.Since(started).Milliseconds()
	switch {
	case run.timedOut:
		result.Status, result.Reason = StatusTimeout, run.reason
	case run.unavail:
		result.Status, result.Reason = StatusUnavailable, run.reason
	case run.incompat:
		result.Status, result.Reason = StatusIncompatible, run.reason
	case run.launchErr != nil:
		result.Status, result.Reason = StatusUnavailable, run.launchErr.Error()
	default:
		result.Status = StatusPass
	}
	return result
}

// classifyCompileFailure treats a rejected source as incompatible unless the
// compiler's own process result exactly fulfils this conformance case. This
// prevents a backend-subset rejection from masquerading as a runtime semantic
// divergence; successfully compiled programs are still compared byte-for-byte.
func classifyCompileFailure(compiled processResult, expected Expected) processResult {
	if compiled.actual.Stdout == expected.Stdout && compiled.actual.Stderr == expected.Stderr && compiled.actual.ExitCode == expected.ExitCode {
		return compiled
	}
	compiled.incompat = true
	compiled.reason = strings.TrimSpace(compiled.actual.Stderr)
	if compiled.reason == "" {
		compiled.reason = "source is outside this engine's executable subset"
	}
	return compiled
}

func process(ctx context.Context, executable string, args []string, directory, stdin string) processResult {
	started := time.Now()
	result := processResult{}
	if executable == "" {
		result.launchErr = errors.New("empty executable path")
		return result
	}
	command := exec.CommandContext(ctx, executable, args...)
	command.Dir = directory
	command.Stdin = strings.NewReader(stdin)
	var stdout, stderr strings.Builder
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	result.elapsed = time.Since(started)
	result.actual.Stdout, result.actual.Stderr = stdout.String(), stderr.String()
	if ctx.Err() == context.DeadlineExceeded {
		result.timedOut = true
		result.actual.ExitCode = 124
		result.actual.Stderr = "conformance timeout"
		return result
	}
	if err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			result.actual.ExitCode = exitError.ExitCode()
		} else {
			result.launchErr = err
			return result
		}
	}
	return result
}

func writeFixture(root, name, content string) error {
	clean := filepath.Clean(name)
	if filepath.IsAbs(name) || filepath.VolumeName(name) != "" || strings.Contains(name, "\\") || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || strings.ContainsRune(name, '\x00') {
		return fmt.Errorf("fixture path escapes temporary directory: %s", name)
	}
	target := filepath.Join(root, clean)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, []byte(content), 0o644)
}

func resolveTell(explicit string) string {
	if explicit != "" {
		return resolveExecutable(explicit)
	}
	if path := os.Getenv("TELL_NATIVE_BIN"); path != "" {
		return resolveExecutable(path)
	}
	if executable, err := os.Executable(); err == nil {
		return executable
	}
	return ""
}

func resolveTellC(explicit string) string {
	if explicit != "" {
		return resolveExecutable(explicit)
	}
	if env := os.Getenv("TELL_C_COMPILER"); env != "" {
		if path := resolveExecutable(env); path != "" {
			return path
		}
	}
	for _, candidate := range []string{"tellc", filepath.Join("build", "tellc", "tellc"), filepath.Join("TellC", "build", "tellc"), filepath.Join("build", "tellc-linux", "tellc-linux-x86_64")} {
		if path := resolveExecutable(candidate); path != "" {
			return path
		}
	}
	return ""
}

// resolveExecutable always returns an absolute executable path. Each engine
// runs with a per-case temporary working directory, so retaining a relative
// --tell/--tellc path would make a valid binary appear to be unavailable.
func resolveExecutable(value string) string {
	path, err := exec.LookPath(value)
	if err != nil {
		info, statErr := os.Stat(value)
		if statErr != nil || info.IsDir() {
			return ""
		}
		path = value
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return absolute
}

func resolvePath(root, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(root, path)
}

func executableName() string {
	if filepath.Separator == '\\' {
		return "tellc-output.exe"
	}
	return "tellc-output"
}
