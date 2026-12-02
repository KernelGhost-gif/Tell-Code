package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/KernelGhost-gif/Tell-Code/native/internal/tell"
)

func runTraceCommand(args []string, input io.Reader, output, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("trace", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	jsonl := flags.Bool("jsonl", false, "write versioned JSON Lines trace events to stdout")
	maxEvents := flags.Int("max-events", tell.DefaultMaxTraceEvents, "maximum number of trace events")
	if err := flags.Parse(args); err != nil {
		return 64
	}
	if !*jsonl {
		fmt.Fprintln(diagnostics, "usage: tell trace --jsonl [--max-events N] <program.tell>")
		return 64
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(diagnostics, "tell trace expects exactly one source file")
		return 64
	}
	filename := flags.Arg(0)
	source, err := os.ReadFile(filename)
	if err != nil {
		fmt.Fprintf(diagnostics, "tell trace: cannot read %q: %v\n", filename, err)
		return 74
	}
	if input == nil {
		input = os.Stdin
	}
	if output == nil {
		output = io.Discard
	}
	err = tell.RunWithTrace(string(source), filename, input, output, tell.TraceOptions{MaxEvents: *maxEvents})
	if err == nil {
		return 0
	}
	var sourceError *tell.Error
	if errors.As(err, &sourceError) {
		switch sourceError.Kind {
		case "SyntaxError":
			return 64
		case "IOError":
			return 74
		}
	}
	return 70
}
