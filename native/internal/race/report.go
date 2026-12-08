package race

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func comparable(result EngineResult) bool {
	return result.Status == StatusPass || result.Status == StatusDivergent
}

func resultsDiffer(left, right EngineResult) bool {
	return left.Actual.Stdout != right.Actual.Stdout || left.Actual.Stderr != right.Actual.Stderr || left.Actual.ExitCode != right.Actual.ExitCode
}

func firstDivergentPair(results []EngineResult) []EngineName {
	for i := range results {
		for j := i + 1; j < len(results); j++ {
			if comparable(results[i]) && comparable(results[j]) && resultsDiffer(results[i], results[j]) {
				return []EngineName{results[i].Name, results[j].Name}
			}
		}
	}
	return nil
}

func runSpecificEngines(options Options, test TestCase, names ...EngineName) []EngineResult {
	results := make([]EngineResult, 0, len(names))
	for _, name := range names {
		results = append(results, executeEngine(options, name, test))
	}
	return results
}

func mismatchReason(expected Expected, actual Actual) string {
	var fields []string
	if expected.Stdout != actual.Stdout {
		fields = append(fields, "stdout")
	}
	if expected.Stderr != actual.Stderr {
		fields = append(fields, "stderr")
	}
	if expected.ExitCode != actual.ExitCode {
		fields = append(fields, "exit_code")
	}
	return "expected process contract mismatch: " + strings.Join(fields, ", ")
}

func accumulate(report *Report, result CaseResult) {
	for _, engine := range result.Engines {
		summary := findEngineSummary(&report.Engines, engine.Name)
		summary.Results = append(summary.Results, engine)
		switch engine.Status {
		case StatusIncompatible:
			report.Summary.Incompatible++
		case StatusUnavailable:
			report.Summary.Unavailable++
		case StatusTimeout:
			report.Summary.Timeouts++
		case StatusPass:
			report.Summary.Passed++
		}
	}
	if result.Divergent {
		report.Summary.Divergent++
	}
}

func findEngineSummary(summaries *[]EngineSummary, name EngineName) *EngineSummary {
	for index := range *summaries {
		if (*summaries)[index].Name == name {
			return &(*summaries)[index]
		}
	}
	*summaries = append(*summaries, EngineSummary{Name: name, Status: StatusPass})
	return &(*summaries)[len(*summaries)-1]
}

func finishReport(report *Report) {
	for index := range report.Engines {
		anyPass, anyDivergent, allUnavailable, allIncompatible := false, false, true, true
		for _, result := range report.Engines[index].Results {
			if result.Status == StatusPass {
				anyPass = true
			}
			if result.Status == StatusDivergent || result.Status == StatusTimeout {
				anyDivergent = true
			}
			if result.Status != StatusUnavailable {
				allUnavailable = false
			}
			if result.Status != StatusIncompatible {
				allIncompatible = false
			}
		}
		switch {
		case anyDivergent:
			report.Engines[index].Status = StatusDivergent
		case anyPass:
			report.Engines[index].Status = StatusPass
		case allIncompatible:
			report.Engines[index].Status = StatusIncompatible
		case allUnavailable:
			report.Engines[index].Status = StatusUnavailable
		default:
			report.Engines[index].Status = StatusUnavailable
		}
	}
	if len(report.Divergences) > 0 || report.Summary.Divergent > 0 || report.Summary.Timeouts > 0 {
		report.Verdict = "DIVERGENT"
	} else if report.Summary.Passed == 0 {
		report.Verdict = "NO_COMPATIBLE_ENGINES"
	} else {
		report.Verdict = "PASS"
	}
}

func buildDivergences(test TestCase, result CaseResult) []Divergence {
	pair := firstDivergentPair(result.Engines)
	if pair != nil {
		selected := make([]EngineResult, 0, 2)
		for _, engineResult := range result.Engines {
			if engineResult.Name == pair[0] || engineResult.Name == pair[1] {
				selected = append(selected, engineResult)
			}
		}
		return []Divergence{{Case: test.Name, Source: test.SourceCode, LineCount: countLines(test.SourceCode), Engines: pair, Reason: "compatible engines produced different process output or exit status", Minimized: false, Reverified: true, Results: selected}}
	}
	// All available engines can agree with one another and still violate the
	// checked-in process oracle. Preserve that single-engine regression instead
	// of dropping it because no peer-to-peer pair differs.
	var divergences []Divergence
	for _, engineResult := range result.Engines {
		if engineResult.Status != StatusDivergent {
			continue
		}
		divergences = append(divergences, Divergence{
			Case: test.Name, Source: test.SourceCode, LineCount: countLines(test.SourceCode),
			Engines: []EngineName{engineResult.Name}, Reason: engineResult.Reason,
			Minimized: false, Reverified: true, Results: []EngineResult{engineResult},
		})
	}
	return divergences
}

func countLines(source string) int {
	if source == "" {
		return 0
	}
	return len(strings.Split(strings.TrimSuffix(source, "\n"), "\n"))
}

func exportCounterexample(options Options, divergence Divergence, results []EngineResult) (string, error) {
	options = normalizeOptions(options)
	baselineOutput := ""
	interpreterPresent := false
	for _, result := range results {
		if result.Name == GoInterp && comparable(result) {
			baselineOutput = result.Actual.Stdout
			interpreterPresent = true
			break
		}
	}
	if !interpreterPresent {
		// The counterexample was reverified against the divergent pair. Obtain the
		// canonical legacy core.json output from the Go interpreter, not whichever
		// engine happened to be first in the pair.
		interpreter := executeEngine(options, GoInterp, TestCase{Name: divergence.Case, Filename: "fuzz-minimized.tell", SourceCode: divergence.Source})
		if !comparable(interpreter) || interpreter.Actual.ExitCode != 0 {
			return "", fmt.Errorf("race: minimized counterexample is not valid in go-interp")
		}
		baselineOutput = interpreter.Actual.Stdout
	}
	stdoutDiffers := resultsDifferOnStdout(results)
	if stdoutDiffers {
		corePath := resolvePath(options.WorkingRoot, options.ExportPath)
		var existing []struct {
			Name   string `json:"name"`
			Source string `json:"source"`
			Output string `json:"output"`
		}
		if data, err := os.ReadFile(corePath); err == nil {
			if err := json.Unmarshal(data, &existing); err != nil {
				return "", fmt.Errorf("race: decode export corpus: %w", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		alreadyPresent := false
		for _, item := range existing {
			if item.Source == divergence.Source {
				alreadyPresent = true
				break
			}
		}
		if !alreadyPresent {
			name := fmt.Sprintf("fuzz seed %d: %s", options.Seed, divergence.Case)
			existing = append(existing, struct {
				Name   string `json:"name"`
				Source string `json:"source"`
				Output string `json:"output"`
			}{Name: name, Source: divergence.Source, Output: baselineOutput})
			if err := writeJSONAtomic(corePath, existing); err != nil {
				return "", err
			}
		}
	}
	// Keep stderr and exit-status mismatches too; core.json cannot represent them.
	extendedPath := resolvePath(options.WorkingRoot, options.ExtendedPath)
	var rows []Divergence
	if data, err := os.ReadFile(extendedPath); err == nil {
		if err := json.Unmarshal(data, &rows); err != nil {
			return "", fmt.Errorf("race: decode extended divergence corpus: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	alreadyPresent := false
	for _, item := range rows {
		if item.Source == divergence.Source && strings.Join(engineStrings(item.Engines), ",") == strings.Join(engineStrings(divergence.Engines), ",") {
			alreadyPresent = true
			break
		}
	}
	if !alreadyPresent {
		rows = append(rows, divergence)
		if err := writeJSONAtomic(extendedPath, rows); err != nil {
			return "", err
		}
	}
	if stdoutDiffers {
		return options.ExportPath, nil
	}
	return options.ExtendedPath, nil
}

func resultsDifferOnStdout(results []EngineResult) bool {
	for i := range results {
		for j := i + 1; j < len(results); j++ {
			if comparable(results[i]) && comparable(results[j]) && results[i].Actual.Stdout != results[j].Actual.Stdout {
				return true
			}
		}
	}
	return false
}

func engineStrings(engines []EngineName) []string {
	items := make([]string, len(engines))
	for index, engine := range engines {
		items[index] = string(engine)
	}
	return items
}

func writeJSONAtomic(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o644); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// Keep deterministic ordering for consumers that compare reports across runs.
func SortReport(report *Report) {
	sort.Slice(report.Engines, func(i, j int) bool { return report.Engines[i].Name < report.Engines[j].Name })
	for i := range report.Cases {
		sort.Slice(report.Cases[i].Engines, func(a, b int) bool { return report.Cases[i].Engines[a].Name < report.Cases[i].Engines[b].Name })
	}
}
