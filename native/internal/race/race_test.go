package race

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGenerateProgramIsDeterministicAndBounded(t *testing.T) {
	first := GenerateProgram(newDeterministicRNG(8172), 0)
	second := GenerateProgram(newDeterministicRNG(8172), 0)
	if first != second {
		t.Fatalf("same seed generated different programs:\n%s\n%s", first, second)
	}
	lines := countLines(first)
	if lines < 3 || lines > 6 {
		t.Fatalf("generated program has %d lines; want 3–6", lines)
	}
	if !strings.HasPrefix(first, "let number v0 be ") || !strings.HasSuffix(first, "say v") && !strings.Contains(first, "\nsay v") {
		t.Fatalf("generated program is outside the typed Tell subset:\n%s", first)
	}
}

func TestMinimizePreservesFailureAndMinimumLineCount(t *testing.T) {
	source := "one\ntwo\nkeep\nthree\nfour\n"
	shrunk := Minimize(source, 3, func(candidate string) bool {
		return strings.Contains(candidate, "keep") && strings.Contains(candidate, "one")
	})
	if !strings.Contains(shrunk, "keep") || !strings.Contains(shrunk, "one") {
		t.Fatalf("minimizer lost the failure predicate:\n%s", shrunk)
	}
	if got := countLines(shrunk); got < 3 {
		t.Fatalf("minimizer returned %d lines; minimum is 3", got)
	}
}

func TestMinimizeReturnsOriginalWhenNothingCanBeRemoved(t *testing.T) {
	source := "one\ntwo\nthree\nfour\n"
	got := Minimize(source, 3, func(candidate string) bool { return candidate == source })
	if got != source {
		t.Fatalf("got %q, want original %q", got, source)
	}
}

func TestWriteFixtureRejectsTraversal(t *testing.T) {
	for _, name := range []string{"../escape.tell", "nested/../../escape.tell", `C:\\escape.tell`, `nested\\escape.tell`} {
		if err := writeFixture(t.TempDir(), name, "bad"); err == nil {
			t.Errorf("writeFixture accepted unsafe path %q", name)
		}
	}
}

func TestProcessCapturesStdoutStderrAndExitCodeExactly(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("shell fixture uses POSIX sh")
	}
	directory := t.TempDir()
	script := filepath.Join(directory, "fixture.sh")
	body := "#!/bin/sh\nprintf 'out\\r\\n'\nprintf 'err\\n' >&2\nexit 7\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	result := process(context.Background(), script, nil, directory, "")
	if result.actual.Stdout != "out\r\n" || result.actual.Stderr != "err\n" || result.actual.ExitCode != 7 {
		t.Fatalf("unexpected process result: %#v", result)
	}
}

func TestProcessTimeoutIsExplicit(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("shell fixture uses POSIX sh")
	}
	directory := t.TempDir()
	script := filepath.Join(directory, "slow.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	result := process(ctx, script, nil, directory, "")
	if !result.timedOut || result.actual.ExitCode != 124 {
		t.Fatalf("timeout not normalized: %#v", result)
	}
}

func TestResultsDifferIncludesAllThreeProcessChannels(t *testing.T) {
	base := EngineResult{Status: StatusPass, Actual: Actual{Stdout: "a", Stderr: "b", ExitCode: 0}}
	for _, changed := range []EngineResult{
		{Status: StatusPass, Actual: Actual{Stdout: "x", Stderr: "b", ExitCode: 0}},
		{Status: StatusPass, Actual: Actual{Stdout: "a", Stderr: "x", ExitCode: 0}},
		{Status: StatusPass, Actual: Actual{Stdout: "a", Stderr: "b", ExitCode: 1}},
	} {
		if !resultsDiffer(base, changed) {
			t.Errorf("resultsDiffer missed mismatch: %#v", changed.Actual)
		}
	}
}

func TestRunConformanceRacesAllFiveProcessAdapters(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("fake process adapters use POSIX shell scripts")
	}
	root := t.TempDir()
	fakeTell := filepath.Join(root, "tell")
	fakeTellSource := `#!/bin/sh
if [ "$1" = "build" ]; then
  printf '#!/bin/sh\nprintf "ok\\n"\n' > "$3"
  chmod +x "$3"
  exit 0
fi
printf 'ok\n'
`
	if err := os.WriteFile(fakeTell, []byte(fakeTellSource), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeTellC := filepath.Join(root, "tellc")
	fakeTellCSource := `#!/bin/sh
if [ "$1" = "--jit" ]; then
  printf 'ok\n'
  exit 0
fi
if [ "$2" = "-o" ]; then
  printf '#!/bin/sh\nprintf "ok\\n"\n' > "$3"
  chmod +x "$3"
  exit 0
fi
exit 2
`
	if err := os.WriteFile(fakeTellC, []byte(fakeTellCSource), 0o755); err != nil {
		t.Fatal(err)
	}
	core := `[ {"name":"fixture","source":"say 1","output":"ok\n"} ]`
	runtime := `{"schema_version":1,"tests":[{"name":"fixture","filename":"fixture.tell","source_code":"say 1\n","expected_stdout":"ok\n","expected_stderr":"","expected_exit_code":0}]}`
	if err := os.WriteFile(filepath.Join(root, "core.json"), []byte(core), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "runtime.json"), []byte(runtime), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := RunConformance(Options{
		TellPath: fakeTell, TellCPath: fakeTellC,
		CorePath: "core.json", RuntimePath: "runtime.json",
		WorkingRoot: root, Timeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != "PASS" || report.Summary.Cases != 2 {
		t.Fatalf("unexpected conformance report: verdict=%s summary=%#v", report.Verdict, report.Summary)
	}
	if len(report.Engines) != 5 {
		t.Fatalf("got %d engine summaries; want five", len(report.Engines))
	}
	for _, engine := range report.Engines {
		if engine.Status != StatusPass || len(engine.Results) != 2 {
			t.Errorf("engine %s did not pass both fixtures: %#v", engine.Name, engine)
		}
	}
}

func TestRunFuzzMinimizesReverifiesAndExports(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("fake process adapters use POSIX shell scripts")
	}
	root := t.TempDir()
	fakeTell := filepath.Join(root, "tell")
	if err := os.WriteFile(fakeTell, []byte("#!/bin/sh\nprintf 'left\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeTellC := filepath.Join(root, "tellc")
	fakeTellCSource := `#!/bin/sh
if [ "$1" = "--jit" ]; then
  printf 'right\n'
  exit 0
fi
if [ "$2" = "-o" ]; then
  printf '#!/bin/sh\nexit 0\n' > "$3"
  chmod +x "$3"
  exit 0
fi
exit 2
`
	if err := os.WriteFile(fakeTellC, []byte(fakeTellCSource), 0o755); err != nil {
		t.Fatal(err)
	}
	corePath := filepath.Join(root, "core.json")
	if err := os.WriteFile(corePath, []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := RunFuzz(Options{
		TellPath: fakeTell, TellCPath: fakeTellC,
		CorePath: "core.json", ExportPath: "core.json", ExtendedPath: "race-divergences.json",
		Engines: []EngineName{GoInterp, TellCORC}, Seed: 991, Iterations: 1,
		WorkingRoot: root, Timeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != "DIVERGENT" || len(report.Divergences) != 1 {
		t.Fatalf("unexpected fuzz report: %#v", report)
	}
	divergence := report.Divergences[0]
	if !divergence.Minimized || !divergence.Reverified || divergence.LineCount < 3 || divergence.LineCount > 6 {
		t.Fatalf("counterexample was not minimized/reverified: %#v", divergence)
	}
	coreData, err := os.ReadFile(corePath)
	if err != nil {
		t.Fatal(err)
	}
	var coreRows []map[string]any
	if err := json.Unmarshal(coreData, &coreRows); err != nil {
		t.Fatal(err)
	}
	if len(coreRows) != 1 || coreRows[0]["source"] != divergence.Source {
		t.Fatalf("legacy core export is wrong: %s", coreData)
	}
	if _, err := os.Stat(filepath.Join(root, "race-divergences.json")); err != nil {
		t.Fatalf("extended export missing: %v", err)
	}
}
func TestCompileSubsetRejectionIsIncompatibleForRuntimeFailuresToo(t *testing.T) {
	expected := Expected{Stderr: "[RuntimeError] unsupported by this backend\n", ExitCode: 70}
	compiled := processResult{actual: Actual{Stderr: "backend does not support dynamic closures\n", ExitCode: 1}}
	got := classifyCompileFailure(compiled, expected)
	if !got.incompat || got.reason == "" {
		t.Fatalf("backend subset rejection was not classified as incompatible: %#v", got)
	}
}

func TestCompileFailureMatchingOracleRemainsComparable(t *testing.T) {
	expected := Expected{Stderr: "[SyntaxError] bad token\n", ExitCode: 64}
	compiled := processResult{actual: Actual{Stderr: expected.Stderr, ExitCode: expected.ExitCode}}
	got := classifyCompileFailure(compiled, expected)
	if got.incompat {
		t.Fatalf("matching compile diagnostic should remain comparable: %#v", got)
	}
}
func TestResolveExecutableCanonicalizesRelativePath(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "tellc")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(cwd, binary)
	if err != nil {
		t.Fatal(err)
	}
	got := resolveExecutable(relative)
	if !filepath.IsAbs(got) {
		t.Fatalf("resolveExecutable(%q) = %q, want absolute path", relative, got)
	}
	if filepath.Clean(got) != filepath.Clean(binary) {
		t.Fatalf("resolveExecutable(%q) = %q, want %q", relative, got, binary)
	}
}

func TestLegacyCoreCasesLoadModuleFixturesAndOnlyExpectStdout(t *testing.T) {
	root := t.TempDir()
	modules := filepath.Join(root, "modules")
	if err := os.MkdirAll(modules, 0o755); err != nil {
		t.Fatal(err)
	}
	moduleSource := "Say \"loaded\".\n"
	if err := os.WriteFile(filepath.Join(modules, "helpers.tell"), []byte(moduleSource), 0o644); err != nil {
		t.Fatal(err)
	}
	rows := []map[string]string{{
		"name": "module",
		"source": `Use the module "helpers.tell" as helpers.`,
		"output": "loaded\n",
	}}
	core, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	corePath := filepath.Join(root, "core.json")
	if err := os.WriteFile(corePath, core, 0o644); err != nil {
		t.Fatal(err)
	}
	cases, err := loadCoreCases(corePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 1 || !cases[0].StdoutOnly {
		t.Fatalf("legacy core case should be stdout-only: %#v", cases)
	}
	if got := cases[0].Files["helpers.tell"]; got != moduleSource {
		t.Fatalf("module fixture = %q, want %q", got, moduleSource)
	}
}

func TestLegacyCoreOracleIgnoresUnspecifiedStderrAndExit(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("fixture uses POSIX sh")
	}
	root := t.TempDir()
	executable := filepath.Join(root, "tell")
	script := strings.Join([]string{
		"#!/bin/sh",
		"printf 'expected\\n'",
		"printf 'diagnostic\\n' >&2",
		"exit 70",
		"",
	}, "\n")
	if err := os.WriteFile(executable, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	testCase := TestCase{
		Name: "stdout-only legacy case", Filename: "program.tell", SourceCode: "say 1",
		ExpectedStdout: "expected\n", StdoutOnly: true,
	}
	options := normalizeOptions(Options{TellPath: executable, Engines: []EngineName{GoInterp}, WorkingRoot: root})
	result := runCase(options, testCase, true)
	if result.Engines[0].Status != StatusPass {
		t.Fatalf("stdout-only oracle must not invent stderr/exit expectations: %#v", result.Engines[0])
	}
	if result.Oracle != "stdout-only" {
		t.Fatalf("report oracle = %q, want stdout-only", result.Oracle)
	}
}

func TestLegacyCoreOracleStillComparesProcessOutputBetweenEngines(t *testing.T) {
	result := CaseResult{
		Name: "legacy core", Oracle: "stdout-only",
		Engines: []EngineResult{
			{Name: GoInterp, Status: StatusPass, Actual: Actual{Stdout: "same\n", Stderr: "left error\n", ExitCode: 70}},
			{Name: GoBytecode, Status: StatusPass, Actual: Actual{Stdout: "same\n", Stderr: "right error\n", ExitCode: 70}},
		},
	}
	markPairwiseDivergences(&result)
	if !result.Divergent {
		t.Fatal("stdout-only oracle must not suppress full process comparison between engines")
	}
	if result.Engines[0].Status != StatusDivergent || result.Engines[1].Status != StatusDivergent {
		t.Fatalf("pairwise process mismatch must mark both engines divergent: %#v", result.Engines)
	}
}
func TestStaticTypeCheckIsIncompatibleWithExecutionOnlyVMEngines(t *testing.T) {
	caseFile := TestCase{Name: "static type check", Filename: "types.tell", SourceCode: "let number n be 1", TypeCheck: true}
	for _, engine := range []EngineName{GoBytecode, GoJIT} {
		t.Run(string(engine), func(t *testing.T) {
			result := executeEngine(Options{}, engine, caseFile)
			if result.Status != StatusIncompatible {
				t.Fatalf("type-check-only case got %s, want INCOMPATIBLE: %#v", result.Status, result)
			}
		})
	}
}
