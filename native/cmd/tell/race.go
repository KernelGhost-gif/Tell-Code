package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	tracerace "github.com/KernelGhost-gif/Tell-Code/native/internal/race"
)

// init provides the race subcommand without touching main.go, which is shared
// with the JIT-OSR agent. Other CLI commands continue to the normal main().
func init() {
	if len(os.Args) > 1 && os.Args[1] == "race" {
		os.Exit(runRaceCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
}

func runRaceCommand(args []string, output, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("race", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	conformance := flags.Bool("conformance", false, "run core.json and runtime-v1.json against every compatible engine")
	fuzz := flags.Bool("fuzz", false, "generate seeded programs, compare engines, and minimize divergences")
	seed := flags.Int64("seed", 20261208, "deterministic fuzzer seed")
	iterations := flags.Int("iterations", 25, "number of generated programs in fuzz mode")
	engineText := flags.String("engines", "go-interp,go-bytecode,go-jit,tellc-aot,tellc-orc", "comma-separated engine list")
	tellPath := flags.String("tell", "", "native Go Tell executable (defaults to the running tell binary)")
	tellcPath := flags.String("tellc", "", "TellC compiler path (or set TELL_C_COMPILER)")
	corePath := flags.String("core", "conformance/core.json", "legacy core conformance corpus")
	runtimePath := flags.String("runtime", "conformance/runtime-v1.json", "process-level runtime-v1 corpus")
	exportPath := flags.String("export", "conformance/core.json", "append stdout counterexamples in core.json format")
	extendedPath := flags.String("extended-export", "conformance/race-divergences-v1.json", "append full stderr/exit counterexamples")
	timeout := flags.Duration("timeout", 10*time.Second, "maximum execution time per engine and case")
	workingRoot := flags.String("root", "", "repository root used to resolve corpora and TellC candidates")
	jsonOutput := flags.Bool("json", false, "write the complete versioned JSON report to stdout")
	reportPath := flags.String("report", "", "also write the complete JSON report to this file")
	if err := flags.Parse(args); err != nil {
		return 64
	}
	if *conformance == *fuzz {
		fmt.Fprintln(diagnostics, "usage: tell race (--conformance | --fuzz) [options]")
		return 64
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(diagnostics, "tell race does not accept positional arguments")
		return 64
	}
	engines, err := parseRaceEngines(*engineText)
	if err != nil {
		fmt.Fprintf(diagnostics, "tell race: %v\n", err)
		return 64
	}
	if *iterations < 1 || *iterations > 100000 {
		fmt.Fprintln(diagnostics, "tell race: --iterations must be between 1 and 100000")
		return 64
	}
	if *timeout <= 0 {
		fmt.Fprintln(diagnostics, "tell race: --timeout must be positive")
		return 64
	}
	root := *workingRoot
	if root == "" {
		root, err = os.Getwd()
		if err != nil {
			fmt.Fprintf(diagnostics, "tell race: cannot determine working directory: %v\n", err)
			return 2
		}
	}
	options := tracerace.Options{
		TellPath: *tellPath, TellCPath: *tellcPath,
		CorePath: *corePath, RuntimePath: *runtimePath,
		ExportPath: *exportPath, ExtendedPath: *extendedPath,
		Engines: engines, Timeout: *timeout, Seed: *seed,
		Iterations: *iterations, WorkingRoot: root,
	}
	var report tracerace.Report
	if *conformance {
		report, err = tracerace.RunConformance(options)
	} else {
		report, err = tracerace.RunFuzz(options)
	}
	if err != nil {
		fmt.Fprintf(diagnostics, "tell race: %v\n", err)
		return 2
	}
	tracerace.SortReport(&report)
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		fmt.Fprintf(diagnostics, "tell race: encode report: %v\n", err)
		return 2
	}
	encoded = append(encoded, '\n')
	if *reportPath != "" {
		if err := os.WriteFile(*reportPath, encoded, 0o644); err != nil {
			fmt.Fprintf(diagnostics, "tell race: write report: %v\n", err)
			return 2
		}
	}
	if *jsonOutput {
		if _, err := output.Write(encoded); err != nil {
			fmt.Fprintf(diagnostics, "tell race: write JSON report: %v\n", err)
			return 2
		}
	} else {
		printRaceSummary(output, report)
	}
	switch report.Verdict {
	case "DIVERGENT":
		return 1
	case "NO_COMPATIBLE_ENGINES":
		return 2
	default:
		return 0
	}
}

func parseRaceEngines(value string) ([]tracerace.EngineName, error) {
	allowed := map[string]tracerace.EngineName{}
	for _, name := range tracerace.DefaultEngines {
		allowed[string(name)] = name
	}
	seen := make(map[tracerace.EngineName]bool)
	var engines []tracerace.EngineName
	for _, item := range strings.Split(value, ",") {
		name := strings.TrimSpace(strings.ToLower(item))
		engine, exists := allowed[name]
		if !exists {
			return nil, fmt.Errorf("unknown engine %q", name)
		}
		if seen[engine] {
			return nil, fmt.Errorf("duplicate engine %q", name)
		}
		seen[engine] = true
		engines = append(engines, engine)
	}
	if len(engines) == 0 {
		return nil, fmt.Errorf("--engines must contain at least one engine")
	}
	return engines, nil
}

func printRaceSummary(output io.Writer, report tracerace.Report) {
	fmt.Fprintf(output, "Tell race %s: %s\n", report.Mode, report.Verdict)
	fmt.Fprintf(output, "Cases: %d | Engine passes: %d | Divergent cases: %d | Incompatible: %d | Unavailable: %d | Timeouts: %d\n",
		report.Summary.Cases, report.Summary.Passed, report.Summary.Divergent,
		report.Summary.Incompatible, report.Summary.Unavailable, report.Summary.Timeouts)
	for _, engine := range report.Engines {
		fmt.Fprintf(output, "  %-12s %s (%d case results)\n", engine.Name, engine.Status, len(engine.Results))
	}
	for _, divergence := range report.Divergences {
		fmt.Fprintf(output, "  DIVERGENCE %s: %s / %d lines / verified=%t\n", divergence.Case,
			strings.Join(engineNames(divergence.Engines), " vs "), divergence.LineCount, divergence.Reverified)
		if divergence.ExportedTo != "" {
			fmt.Fprintf(output, "    exported: %s\n", divergence.ExportedTo)
		}
	}
}

func engineNames(engines []tracerace.EngineName) []string {
	result := make([]string, len(engines))
	for index, name := range engines {
		result[index] = string(name)
	}
	return result
}
