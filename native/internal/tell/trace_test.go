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


func TestRunWithTraceEmitsNestedLoopCoordinatesAndDeltas(t *testing.T) {
	source := "Let total be 0.\nRepeat 2 times:\n    For each increment in [1, 2]:\n        Set total to total plus increment.\n        Say total.\n    End loop.\nEnd repeat.\nSay total.\n"
	var output bytes.Buffer
	if err := RunWithTrace(source, "nested-loops.tell", strings.NewReader(""), &output, TraceOptions{}); err != nil { t.Fatalf("RunWithTrace: %v", err) }
	events := decodeTraceEvents(t, &output)
	var body []TraceEvent
	for _, event := range events { if event.Type=="statement" && event.Line==4 { body=append(body,event) } }
	if len(body)!=4 { t.Fatalf("want four loop-body statements, got %#v",body) }
	if len(body[0].LoopPath)!=2 { t.Fatalf("missing nested path: %#v",body[0]) }
	outerID, innerID := body[0].LoopPath[0].LoopID, body[0].LoopPath[1].LoopID
	if outerID==0 || innerID==0 || outerID==innerID { t.Fatalf("invalid loop identities: %#v",body[0].LoopPath) }
	wantOuter, wantInner := []uint64{1,1,2,2}, []uint64{1,2,1,2}
	for i,event := range body {
		if len(event.LoopPath)!=2 || event.LoopPath[0].LoopID!=outerID || event.LoopPath[0].Iteration!=wantOuter[i] ||
			event.LoopPath[1].LoopID!=innerID || event.LoopPath[1].Iteration!=wantInner[i] ||
			event.LoopID!=innerID || event.Iteration!=wantInner[i] { t.Fatalf("incorrect loop path %d: %#v",i,event) }
		if len(event.Changes)==0 || event.Changes[0].Name!="total" || event.Changes[0].Kind!="changed" { t.Fatalf("missing total delta: %#v",event.Changes) }
	}
	outside,ok:=findTraceEvent(events,"statement",8)
	if !ok || outside.LoopID!=0 || len(outside.LoopPath)!=0 { t.Fatalf("loop context leaked: %#v",outside) }
}

func TestRunWithTraceDetectsSameShapeCollectionMutation(t *testing.T) {
	source := "Let items be [1, 2].\nSet items[0] to 9.\n"
	var output bytes.Buffer
	if err:=RunWithTrace(source,"collection-delta.tell",strings.NewReader(""),&output,TraceOptions{}); err!=nil { t.Fatalf("RunWithTrace: %v",err) }
	events:=decodeTraceEvents(t,&output)
	statement,ok:=findTraceEvent(events,"statement",2)
	if !ok || len(statement.Changes)!=1 { t.Fatalf("expected one collection delta: %#v",statement) }
	change:=statement.Changes[0]
	if change.Name!="items" || change.Kind!="changed" || change.Before==nil || change.After==nil { t.Fatalf("bad collection delta: %#v",change) }
	if change.Before.Shape==nil || change.After.Shape==nil || change.Before.Shape.Length!=2 || change.After.Shape.Length!=2 ||
		change.Before.Fingerprint==change.After.Fingerprint { t.Fatalf("same-shape write was missed: %#v",change) }
}

func TestRunWithTraceTracksWhileAndForEachIterations(t *testing.T) {
	tests:=[]struct{name,source string; line int; want []uint64}{
		{name:"while",source:"Let index be 0.\nWhile index is less than 3:\n    Set index to index plus 1.\nEnd loop.\n",line:3,want:[]uint64{1,2,3}},
		{name:"for-each",source:"For each item in [4, 5, 6]:\n    Say item.\nEnd loop.\n",line:2,want:[]uint64{1,2,3}},
	}
	for _,test:=range tests { t.Run(test.name,func(t *testing.T){
		var output bytes.Buffer
		if err:=RunWithTrace(test.source,test.name+".tell",strings.NewReader(""),&output,TraceOptions{}); err!=nil { t.Fatalf("RunWithTrace: %v",err) }
		var got []uint64
		for _,event:=range decodeTraceEvents(t,&output) { if event.Type=="statement" && event.Line==test.line {
			if event.LoopID==0 || len(event.LoopPath)!=1 { t.Fatalf("missing loop coordinates: %#v",event) }
			got=append(got,event.Iteration)
		} }
		if len(got)!=len(test.want) { t.Fatalf("got iterations %v, want %v",got,test.want) }
		for i:=range got { if got[i]!=test.want[i] { t.Fatalf("got iterations %v, want %v",got,test.want) } }
	}) }
}


func TestRunWithTraceLoopContextUnwindsOnBreakContinueAndError(t *testing.T) {
    cases := []struct {
        name string
        source string
        eventLine int
        wantIterations []uint64
        expectRunError bool
        outsideLine int
    }{
        {
            name: "break",
            source: "Repeat 3 times:\\n    Stop this loop.\\nEnd repeat.\\nSay \"outside\".\\n",
            eventLine: 2, wantIterations: []uint64{1}, outsideLine: 4,
        },
        {
            name: "continue",
            source: "Repeat 3 times:\\n    Skip to the next repetition.\\n    Say \"unreachable\".\\nEnd repeat.\\nSay \"outside\".\\n",
            eventLine: 2, wantIterations: []uint64{1, 2, 3}, outsideLine: 5,
        },
        {
            name: "body-error",
            source: "Repeat 1 times:\\n    Raise an error saying \"boom\".\\nEnd repeat.\\n",
            eventLine: 2, wantIterations: []uint64{1}, expectRunError: true,
        },
    }
    for _, test := range cases {
        t.Run(test.name, func(t *testing.T) {
            var output bytes.Buffer
            err := RunWithTrace(test.source, test.name+".tell", strings.NewReader(""), &output, TraceOptions{})
            if test.expectRunError && err == nil { t.Fatal("expected runtime failure") }
            if !test.expectRunError && err != nil { t.Fatalf("RunWithTrace: %v", err) }
            events := decodeTraceEvents(t, &output)
            var iterations []uint64
            for _, event := range events {
                if event.Type == "statement" && event.Line == test.eventLine {
                    if event.LoopID == 0 || len(event.LoopPath) != 1 {
                        t.Fatalf("loop event lost its identity: %#v", event)
                    }
                    iterations = append(iterations, event.Iteration)
                }
            }
            if len(iterations) != len(test.wantIterations) {
                t.Fatalf("iteration sequence got %v, want %v", iterations, test.wantIterations)
            }
            for i := range iterations {
                if iterations[i] != test.wantIterations[i] {
                    t.Fatalf("iteration sequence got %v, want %v", iterations, test.wantIterations)
                }
            }
            if test.outsideLine != 0 {
                outside, ok := findTraceEvent(events, "statement", test.outsideLine)
                if !ok || outside.LoopID != 0 || len(outside.LoopPath) != 0 {
                    t.Fatalf("loop context leaked beyond %s: %#v", test.name, outside)
                }
            }
        })
    }
}
