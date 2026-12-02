package tell

import "io"

// ValidExecutionEngine reports whether engine names a supported execution policy.
func ValidExecutionEngine(engine string) bool { return validExecutionEngine(engine) }

// RunWithTrace executes source through the interpreter and writes versioned
// Glassline JSONL events to trace. Program output is represented by stdout events.
func RunWithTrace(source, filename string, input io.Reader, trace io.Writer, options TraceOptions) error {
	return runWithTrace(source, filename, input, trace, options)
}
