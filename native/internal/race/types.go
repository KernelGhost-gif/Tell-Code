package race

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Status string

const (
	StatusPass         Status = "PASS"
	StatusDivergent    Status = "DIVERGENT"
	StatusIncompatible Status = "INCOMPATIBLE"
	StatusUnavailable  Status = "UNAVAILABLE"
	StatusTimeout      Status = "TIMEOUT"
)

type EngineName string

const (
	GoInterp   EngineName = "go-interp"
	GoBytecode EngineName = "go-bytecode"
	GoJIT      EngineName = "go-jit"
	TellCAOT   EngineName = "tellc-aot"
	TellCORC   EngineName = "tellc-orc"
)

var DefaultEngines = []EngineName{GoInterp, GoBytecode, GoJIT, TellCAOT, TellCORC}

type Expected struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

type Actual struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

type EngineResult struct {
	Name      EngineName `json:"name"`
	Status    Status     `json:"status"`
	Reason    string     `json:"reason,omitempty"`
	Expected  Expected   `json:"expected"`
	Actual    Actual     `json:"actual"`
	ElapsedMS int64      `json:"elapsed_ms"`
}

type CaseResult struct {
	Name      string         `json:"case"`
	Source    string         `json:"source,omitempty"`
	Engines   []EngineResult `json:"engines"`
	Divergent bool           `json:"divergent"`
	Oracle    string         `json:"oracle,omitempty"`
}

type Divergence struct {
	Case       string         `json:"case"`
	Source     string         `json:"source"`
	LineCount  int            `json:"line_count"`
	Engines    []EngineName   `json:"engines"`
	Reason     string         `json:"reason"`
	Minimized  bool           `json:"minimized"`
	Reverified bool           `json:"reverified"`
	ExportedTo string         `json:"exported_to,omitempty"`
	ExpectedBy string         `json:"expected_by,omitempty"`
	ActualBy   string         `json:"actual_by,omitempty"`
	Results    []EngineResult `json:"results,omitempty"`
}

type Summary struct {
	Cases        int `json:"cases"`
	Passed       int `json:"passed"`
	Divergent    int `json:"divergent"`
	Incompatible int `json:"incompatible"`
	Unavailable  int `json:"unavailable"`
	Timeouts     int `json:"timeouts"`
}

type EngineSummary struct {
	Name    EngineName     `json:"name"`
	Status  Status         `json:"status"`
	Results []EngineResult `json:"results"`
}

type Report struct {
	V           int             `json:"v"`
	Mode        string          `json:"mode"`
	Seed        int64           `json:"seed,omitempty"`
	Iterations  int             `json:"iterations,omitempty"`
	Verdict     string          `json:"verdict"`
	Summary     Summary         `json:"summary"`
	Engines     []EngineSummary `json:"engines"`
	Cases       []CaseResult    `json:"cases"`
	Divergences []Divergence    `json:"divergences,omitempty"`
}

type Options struct {
	TellPath     string
	TellCPath    string
	CorePath     string
	RuntimePath  string
	ExportPath   string
	ExtendedPath string
	Engines      []EngineName
	Timeout      time.Duration
	Seed         int64
	Iterations   int
	WorkingRoot  string
}

type TestCase struct {
	Name              string            `json:"name"`
	Filename          string            `json:"filename,omitempty"`
	Source            string            `json:"source,omitempty"`
	SourceCode        string            `json:"source_code,omitempty"`
	Output            string            `json:"output,omitempty"`
	ExpectedStdout    string            `json:"expected_stdout,omitempty"`
	ExpectedStderr    string            `json:"expected_stderr,omitempty"`
	ExpectedExitCode  int               `json:"expected_exit_code,omitempty"`
	Stdin             string            `json:"stdin,omitempty"`
	Files             map[string]string `json:"files,omitempty"`
	MaxCallDepth      int               `json:"max_call_depth,omitempty"`
	MaxLoopIterations int               `json:"max_loop_iterations,omitempty"`
	TimeoutSeconds    int               `json:"timeout_seconds,omitempty"`
	TypeCheck         bool              `json:"type_check,omitempty"`
	StdoutOnly        bool              `json:"-"`
}

type runtimeSuite struct {
	SchemaVersion int        `json:"schema_version"`
	Tests         []TestCase `json:"tests"`
}

type processResult struct {
	actual    Actual
	elapsed   time.Duration
	timedOut  bool
	launchErr error
	incompat  bool
	unavail   bool
	reason    string
}

func normalizeOptions(options Options) Options {
	if options.Timeout <= 0 {
		options.Timeout = 10 * time.Second
	}
	if len(options.Engines) == 0 {
		options.Engines = append([]EngineName(nil), DefaultEngines...)
	}
	if options.CorePath == "" {
		options.CorePath = filepath.Join("conformance", "core.json")
	}
	if options.RuntimePath == "" {
		options.RuntimePath = filepath.Join("conformance", "runtime-v1.json")
	}
	if options.ExportPath == "" {
		options.ExportPath = options.CorePath
	}
	if options.ExtendedPath == "" {
		options.ExtendedPath = filepath.Join("conformance", "race-divergences-v1.json")
	}
	if options.WorkingRoot == "" {
		options.WorkingRoot, _ = os.Getwd()
	}
	return options
}

func RunConformance(options Options) (Report, error) {
	options = normalizeOptions(options)
	corePath := resolvePath(options.WorkingRoot, options.CorePath)
	runtimePath := resolvePath(options.WorkingRoot, options.RuntimePath)
	coreCases, err := loadCoreCases(corePath)
	if err != nil {
		return Report{}, err
	}
	runtimeCases, err := loadRuntimeCases(runtimePath)
	if err != nil {
		return Report{}, err
	}
	cases := append(coreCases, runtimeCases...)
	report := newReport("conformance", options, len(cases))
	for _, test := range cases {
		caseResult := runCase(options, test, true)
		report.Cases = append(report.Cases, caseResult)
		accumulate(&report, caseResult)
		if caseResult.Divergent {
			report.Divergences = append(report.Divergences, buildDivergences(test, caseResult)...)
		}
	}
	finishReport(&report)
	return report, nil
}

func RunFuzz(options Options) (Report, error) {
	options = normalizeOptions(options)
	if options.Iterations <= 0 {
		options.Iterations = 25
	}
	rng := newDeterministicRNG(options.Seed)
	report := newReport("fuzz", options, options.Iterations)
	for iteration := 0; iteration < options.Iterations; iteration++ {
		source := GenerateProgram(rng, iteration)
		test := TestCase{Name: fmt.Sprintf("fuzz-seed-%d-case-%d", options.Seed, iteration), Filename: "fuzz.tell", SourceCode: source}
		caseResult := runCase(options, test, false)
		if pair := firstDivergentPair(caseResult.Engines); pair != nil {
			shrunk := Minimize(source, 3, func(candidate string) bool {
				probe := TestCase{Name: test.Name + "-shrink", Filename: test.Filename, SourceCode: candidate}
				return preservesFuzzDivergence(options, probe, pair)
			})
			verifyCase := TestCase{Name: test.Name + "-minimized", Filename: test.Filename, SourceCode: shrunk}
			verified := runSpecificEngines(options, verifyCase, pair[0], pair[1])
			reverified := preservesFuzzDivergence(options, verifyCase, pair)
			div := Divergence{Case: test.Name, Source: shrunk, LineCount: countLines(shrunk), Engines: pair, Reason: "compatible engines produced different stdout, stderr, or exit status", Minimized: true, Reverified: reverified}
			if reverified {
				path, exportErr := exportCounterexample(options, div, verified)
				if exportErr != nil {
					return report, exportErr
				}
				div.ExportedTo = path
			}
			report.Divergences = append(report.Divergences, div)
			caseResult.Divergent = true
		}
		report.Cases = append(report.Cases, caseResult)
		accumulate(&report, caseResult)
	}
	finishReport(&report)
	return report, nil
}

func newReport(mode string, options Options, cases int) Report {
	return Report{V: 1, Mode: mode, Seed: options.Seed, Iterations: options.Iterations, Summary: Summary{Cases: cases}}
}

func loadCoreCases(path string) ([]TestCase, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("race: read core conformance corpus: %w", err)
	}
	var rows []struct {
		Name   string `json:"name"`
		Source string `json:"source"`
		Output string `json:"output"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("race: decode core conformance corpus: %w", err)
	}
	moduleFiles, err := loadCoreModuleFixtures(filepath.Join(filepath.Dir(path), "modules"))
	if err != nil {
		return nil, err
	}
	cases := make([]TestCase, 0, len(rows))
	for _, row := range rows {
		cases = append(cases, TestCase{
			Name: row.Name, Filename: "conformance.tell", SourceCode: row.Source,
			ExpectedStdout: row.Output, StdoutOnly: true, Files: moduleFiles,
		})
	}
	return cases, nil
}

func loadCoreModuleFixtures(directory string) (map[string]string, error) {
	files := make(map[string]string)
	info, err := os.Stat(directory)
	if err != nil {
		if os.IsNotExist(err) {
			return files, nil
		}
		return nil, fmt.Errorf("race: inspect core module fixtures: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("race: core module fixture path %q is not a directory", directory)
	}
	err = filepath.WalkDir(directory, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".tell") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(directory, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		files[relative] = string(data)
		files["modules/"+relative] = string(data)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("race: load core module fixtures: %w", err)
	}
	return files, nil
}

func loadRuntimeCases(path string) ([]TestCase, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("race: read runtime conformance corpus: %w", err)
	}
	var suite runtimeSuite
	if err := json.Unmarshal(data, &suite); err != nil {
		return nil, fmt.Errorf("race: decode runtime conformance corpus: %w", err)
	}
	if suite.SchemaVersion != 1 {
		return nil, fmt.Errorf("race: unsupported runtime conformance schema version %d", suite.SchemaVersion)
	}
	for index := range suite.Tests {
		if suite.Tests[index].Filename == "" {
			suite.Tests[index].Filename = strings.ReplaceAll(suite.Tests[index].Name, " ", "-") + ".tell"
		}
	}
	return suite.Tests, nil
}
