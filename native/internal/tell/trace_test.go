package tell

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func decodeTraceEvents(t *testing.T, output *bytes.Buffer) []TraceEvent {
	t.Helper()
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 4096), 2*1024*1024)
	events := make([]TraceEvent, 0)
	for scanner.Scan() {
		var event TraceEvent
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			t.Fatalf("decode trace line %q: %v", scanner.Text(), err)
		}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("read trace: %v", err)
	}
	return events
}

func findTraceEvent(events []TraceEvent, eventType string, line int) (TraceEvent, bool) {
	for _, event := range events {
		if event.Type == eventType && (line == 0 || event.Line == line) {
			return event, true
		}
	}
	return TraceEvent{}, false
}

func findTraceBinding(bindings []TraceBinding, name string) (TraceBinding, bool) {
	for _, binding := range bindings {
		if binding.Name == name {
			return binding, true
		}
	}
	return TraceBinding{}, false
}

func TestRunWithTraceCapturesStatementsAndStdout(t *testing.T) {
	source := "Let count be 1.\nSet count to count plus 1.\nSay count.\n"
	var output bytes.Buffer
	if err := RunWithTrace(source, "basic.tell", strings.NewReader(""), &output, TraceOptions{}); err != nil {
		t.Fatalf("RunWithTrace: %v", err)
	}
	events := decodeTraceEvents(t, &output)
	if len(events) != 6 {
		t.Fatalf("expected start + 3 statements + stdout + finish, got %d events: %#v", len(events), events)
	}
	if events[0].Type != "run.started" || events[len(events)-1].Type != "run.finished" {
		t.Fatalf("unexpected trace boundaries: %#v", events)
	}
	for index, event := range events {
		if event.Version != 1 || event.Sequence != uint64(index+1) {
			t.Fatalf("event %d has invalid protocol version/sequence: %#v", index, event)
		}
	}
	stdout, ok := findTraceEvent(events, "stdout", 3)
	if !ok || stdout.Text != "2\n" {
		t.Fatalf("expected captured Say stdout at line 3, got %#v", stdout)
	}
	statement, ok := findTraceEvent(events, "statement", 2)
	if !ok {
		t.Fatal("missing Set statement event")
	}
	count, ok := findTraceBinding(statement.Bindings, "count")
	if !ok || count.Type != "number" || count.Value != "2" {
		t.Fatalf("unexpected count binding: %#v", count)
	}
	for _, binding := range statement.Bindings {
		if strings.HasPrefix(binding.Name, "_") || binding.Name == "len" {
			t.Fatalf("internal or builtin binding leaked into trace: %#v", binding)
		}
	}
}

func TestRunWithTraceCapturesFunctionFramesAndReturns(t *testing.T) {
	source := "To add with value:\n    Give back value plus 1.\nEnd function.\nLet result be add(41).\nSay result.\n"
	var output bytes.Buffer
	if err := RunWithTrace(source, "function.tell", strings.NewReader(""), &output, TraceOptions{}); err != nil {
		t.Fatalf("RunWithTrace: %v", err)
	}
	events := decodeTraceEvents(t, &output)
	returnEvent, ok := findTraceEvent(events, "statement", 2)
	if !ok || returnEvent.Signal != "return" || returnEvent.Result != "42" {
		t.Fatalf("expected function return event with result 42, got %#v", returnEvent)
	}
	local, ok := findTraceBinding(returnEvent.Bindings, "value")
	if !ok || local.Value != "41" {
		t.Fatalf("expected function parameter snapshot, got %#v", returnEvent.Bindings)
	}
	bindEvent, ok := findTraceEvent(events, "statement", 4)
	if !ok {
		t.Fatal("missing caller binding event")
	}
	result, ok := findTraceBinding(bindEvent.Bindings, "result")
	if !ok || result.Value != "42" {
		t.Fatalf("expected caller to observe returned value, got %#v", result)
	}
	stdout, ok := findTraceEvent(events, "stdout", 5)
	if !ok || stdout.Text != "42\n" {
		t.Fatalf("function result was not captured as stdout: %#v", stdout)
	}
}

func TestRunWithTraceSummarizesCollectionShapesAndSortsBindings(t *testing.T) {
	source := "Let zebra be 1.\nLet apple be [1, \"two\", 3].\nSay apple.\n"
	var output bytes.Buffer
	if err := RunWithTrace(source, "shape.tell", strings.NewReader(""), &output, TraceOptions{}); err != nil {
		t.Fatalf("RunWithTrace: %v", err)
	}
	events := decodeTraceEvents(t, &output)
	statement, ok := findTraceEvent(events, "statement", 2)
	if !ok {
		t.Fatal("missing collection declaration event")
	}
	if len(statement.Bindings) < 2 || statement.Bindings[0].Name != "apple" || statement.Bindings[1].Name != "zebra" {
		t.Fatalf("bindings are not sorted: %#v", statement.Bindings)
	}
	apple, ok := findTraceBinding(statement.Bindings, "apple")
	if !ok || apple.Shape == nil || apple.Shape.Kind != "list" || apple.Shape.Length != 3 || apple.Shape.ElementType != "mixed" {
		t.Fatalf("unexpected list shape: %#v", apple)
	}
}

func TestRunWithTraceUsesUnicodeCodePointColumns(t *testing.T) {
	source := "Say \"猫\" plus missing.\n"
	var output bytes.Buffer
	err := RunWithTrace(source, "unicode.tell", strings.NewReader(""), &output, TraceOptions{})
	if err == nil {
		t.Fatal("expected undefined-name runtime error")
	}
	var located *Error
	if !errors.As(err, &located) {
		t.Fatalf("expected source-located error, got %T: %v", err, err)
	}
	if located.Line != 1 || located.Column != 14 {
		t.Fatalf("expected code-point column 14 after a multi-byte rune, got line %d column %d", located.Line, located.Column)
	}
	events := decodeTraceEvents(t, &output)
	errorEvent, ok := findTraceEvent(events, "run.error", 1)
	if !ok || errorEvent.ErrorKind != "RuntimeError" || errorEvent.Column != 14 {
		t.Fatalf("trace did not preserve Unicode source location: %#v", errorEvent)
	}
}

func TestRunWithTraceCapsEventsAndEmitsFinalRecord(t *testing.T) {
	source := "Say 1.\nSay 2.\nSay 3.\nSay 4.\n"
	var output bytes.Buffer
	if err := RunWithTrace(source, "cap.tell", strings.NewReader(""), &output, TraceOptions{MaxEvents: 4}); err != nil {
		t.Fatalf("RunWithTrace: %v", err)
	}
	events := decodeTraceEvents(t, &output)
	if len(events) != 4 {
		t.Fatalf("event cap must include truncation and final records: got %d (%#v)", len(events), events)
	}
	if events[2].Type != "trace.truncated" || events[2].Limit != 4 {
		t.Fatalf("expected truncation marker before final record, got %#v", events)
	}
	if events[3].Type != "run.finished" || events[3].Success == nil || !*events[3].Success {
		t.Fatalf("missing successful final record: %#v", events[3])
	}
	for index, event := range events {
		if event.Sequence != uint64(index+1) {
			t.Fatalf("non-monotonic sequence at %d: %#v", index, event)
		}
	}
}

func TestRunWithTraceEmitsParseAndRuntimeErrors(t *testing.T) {
	tests := []struct {
		name       string
		source     string
		errorKind  string
	}{
		{name: "parse", source: "Say 1 plus ).\n", errorKind: "SyntaxError"},
		{name: "runtime", source: "Say 10 divided by 0.\n", errorKind: "RuntimeError"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			err := RunWithTrace(test.source, test.name+".tell", strings.NewReader(""), &output, TraceOptions{})
			if err == nil {
				t.Fatal("expected execution error")
			}
			events := decodeTraceEvents(t, &output)
			errorEvent, ok := findTraceEvent(events, "run.error", 0)
			if !ok || errorEvent.ErrorKind != test.errorKind {
				t.Fatalf("expected %s run.error event, got %#v", test.errorKind, errorEvent)
			}
			if events[len(events)-1].Type != "run.finished" || events[len(events)-1].Success == nil || *events[len(events)-1].Success {
				t.Fatalf("error trace must end with unsuccessful run.finished: %#v", events[len(events)-1])
			}
		})
	}
}

func TestNewTraceSinkRejectsTooSmallLimit(t *testing.T) {
	if _, err := NewTraceSink(&bytes.Buffer{}, TraceOptions{MaxEvents: 2}); err == nil {
		t.Fatal("expected event limits below three to be rejected")
	}
}
