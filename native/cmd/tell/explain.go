package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/KernelGhost-gif/Tell-Code/native/internal/tell"
)

func runExplainCommand(args []string, output, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("explain", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	jsonOutput := flags.Bool("json", false, "emit the versioned JSON v1 explanation report")
	tracePath := flags.String("trace", "", "optional Glassline JSONL trace file for runtime hotspots and error narration")
	flags.Usage = func() {
		fmt.Fprintln(diagnostics, "Usage: tell explain [--json] [--trace run.jsonl] <program.tell|->")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 64
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 64
	}
	filename := flags.Arg(0)
	var doc *tell.ExplainDocument
	var err error
	if filename == "-" {
		data, readErr := io.ReadAll(os.Stdin)
		if readErr != nil {
			fmt.Fprintf(diagnostics, "tell explain: cannot read stdin: %v\n", readErr)
			return 74
		}
		doc, err = tell.ExplainSource(string(data), "<stdin>")
	} else {
		doc, err = tell.ExplainFile(filename)
	}
	if err != nil {
		fmt.Fprintf(diagnostics, "tell explain: %v\n", err)
		return 64
	}
	if *tracePath != "" {
		traceData, readErr := os.ReadFile(*tracePath)
		if readErr != nil {
			fmt.Fprintf(diagnostics, "tell explain: cannot read trace %q: %v\n", *tracePath, readErr)
			return 74
		}
		if err := tell.AttachTraceExplanation(doc, traceData); err != nil {
			fmt.Fprintf(diagnostics, "tell explain: %v\n", err)
			return 64
		}
	}
	if *jsonOutput {
		encoder := json.NewEncoder(output)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(doc); err != nil {
			fmt.Fprintf(diagnostics, "tell explain: cannot encode JSON: %v\n", err)
			return 70
		}
		return 0
	}
	_, _ = io.WriteString(output, tell.RenderExplanation(doc))
	return 0
}
