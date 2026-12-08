package tell

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// DefaultMaxTraceEvents bounds the number of JSONL records emitted for one run.
const DefaultMaxTraceEvents = 5000

const maxTracePreviewRunes = 160

// TraceOptions controls the amount of execution information retained in a trace.
// A zero MaxEvents selects DefaultMaxTraceEvents. Values below three are rejected
// because a valid trace reserves room for run.started, trace.truncated, and
// run.finished.
type TraceOptions struct {
	MaxEvents int
}

// TraceEvent is one versioned record in the Glassline JSONL protocol.
type TraceEvent struct {
	Version           int             `json:"v"`
	Type              string          `json:"type"`
	Sequence          uint64          `json:"seq"`
	Filename          string          `json:"filename,omitempty"`
	Line              int             `json:"line,omitempty"`
	Column            int             `json:"column,omitempty"`
	Kind              string          `json:"kind,omitempty"`
	Statement         string          `json:"source,omitempty"`
	Bindings          []TraceBinding  `json:"bindings,omitempty"`
	BindingsTruncated bool            `json:"bindings_truncated,omitempty"`
	Text              string          `json:"text,omitempty"`
	Error             string          `json:"error,omitempty"`
	ErrorKind         string          `json:"error_kind,omitempty"`
	Signal            string          `json:"signal,omitempty"`
	Result            string          `json:"result,omitempty"`
	Limit             int             `json:"limit,omitempty"`
	Success           *bool           `json:"success,omitempty"`
}

// TraceBinding is a safe, display-oriented view of one visible Tell binding.
type TraceBinding struct {
	Name  string      `json:"name"`
	Type  string      `json:"type"`
	Value string      `json:"value"`
	Shape *TraceShape `json:"shape,omitempty"`
}

// TraceShape describes the observed size and homogeneous element type of a
// collection without recursively serializing its contents.
type TraceShape struct {
	Kind        string `json:"kind"`
	Length      int    `json:"length"`
	ElementType string `json:"element_type,omitempty"`
	KeyType     string `json:"key_type,omitempty"`
	ValueType   string `json:"value_type,omitempty"`
}

// TraceSink serializes events as newline-delimited JSON. It is safe for use by
// the runtime's statement hooks and output writer.
type TraceSink struct {
	mu        sync.Mutex
	encoder   *json.Encoder
	maxEvents int
	written   int
	sequence  uint64
	truncated bool
	finished  bool
	writeErr  error
	line      int
	column    int
}

// NewTraceSink creates a bounded JSONL trace sink.
func NewTraceSink(writer io.Writer, options TraceOptions) (*TraceSink, error) {
	if writer == nil {
		return nil, fmt.Errorf("trace writer must not be nil")
	}
	if options.MaxEvents == 0 {
		options.MaxEvents = DefaultMaxTraceEvents
	}
	if options.MaxEvents < 3 {
		return nil, fmt.Errorf("trace event limit must be at least 3")
	}
	encoder := json.NewEncoder(writer)
	encoder.SetEscapeHTML(false)
	return &TraceSink{encoder: encoder, maxEvents: options.MaxEvents}, nil
}

// Emit writes an event unless the configured event budget has been exhausted.
// Two records are reserved at the boundary for trace.truncated and run.finished.
func (s *TraceSink) Emit(event TraceEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.emitLocked(event, false)
}

func (s *TraceSink) emitLocked(event TraceEvent, final bool) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	if s.finished {
		return fmt.Errorf("trace is already finished")
	}
	if s.truncated && !final {
		return nil
	}
	if !final && s.written >= s.maxEvents-2 {
		s.truncated = true
		return s.writeLocked(TraceEvent{
			Type:  "trace.truncated",
			Limit: s.maxEvents,
		})
	}
	return s.writeLocked(event)
}

func (s *TraceSink) writeLocked(event TraceEvent) error {
	if event.Version == 0 {
		event.Version = 1
	}
	event.Sequence = s.sequence + 1
	if err := s.encoder.Encode(event); err != nil {
		s.writeErr = err
		return err
	}
	s.sequence++
	s.written++
	return nil
}

func (s *TraceSink) writeStdout(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.emitLocked(TraceEvent{
		Type:     "stdout",
		Line:     s.line,
		Column:   s.column,
		Text:     text,
	}, false)
}

type traceLocation struct {
	line   int
	column int
}

func (s *TraceSink) pushLocation(line, column int) traceLocation {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := traceLocation{line: s.line, column: s.column}
	s.line, s.column = line, column
	return previous
}

func (s *TraceSink) restoreLocation(previous traceLocation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.line, s.column = previous.line, previous.column
}

func (s *TraceSink) finish(success bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		return s.writeErr
	}
	ok := success
	err := s.writeLocked(TraceEvent{Type: "run.finished", Success: &ok})
	s.finished = true
	return err
}

// Err returns the first serialization or destination-writer failure.
func (s *TraceSink) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeErr
}

type traceOutputWriter struct {
	sink *TraceSink
}

func (w traceOutputWriter) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if err := w.sink.writeStdout(string(data)); err != nil {
		return 0, err
	}
	return len(data), nil
}

func (r *runtime) traceStatement(n node, e *env, err error) {
	if r.traceSink == nil {
		return
	}
	kind := n.kind
	if n.simple != nil {
		kind = n.simple.kind
	}
	event := TraceEvent{
		Type:      "statement",
		Filename:  r.filename,
		Line:      n.line,
		Column:    n.column,
		Kind:      kind,
		Statement: n.text,
		Bindings:  r.traceBindings(e),
	}
	var control signal
	if errors.As(err, &control) {
		event.Signal = control.kind
		if control.kind == "return" {
			event.Result = traceValuePreview(control.value)
		}
	} else if err != nil {
		event.Error = err.Error()
	}
	_ = r.traceSink.Emit(event)
}

func (r *runtime) traceBindings(scope *env) []TraceBinding {
	if scope == nil {
		return nil
	}
	seen := make(map[string]struct{})
	bindings := make([]TraceBinding, 0)
	for current := scope; current != nil; current = current.parent {
		names := make([]string, 0, len(current.values))
		for name := range current.values {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if _, exists := seen[name]; exists {
				continue
			}
			seen[name] = struct{}{}
			if strings.HasPrefix(name, "_") {
				continue
			}
			if current == r.global && r.builtinNames[name] {
				continue
			}
			value := current.values[name]
			bindings = append(bindings, TraceBinding{
				Name:  name,
				Type:  typeName(value),
				Value: traceValuePreview(value),
				Shape: traceCollectionShape(value),
			})
		}
	}
	sort.Slice(bindings, func(i, j int) bool {
		return bindings[i].Name < bindings[j].Name
	})
	return bindings
}

func traceCollectionShape(value any) *TraceShape {
	value = unwrapShapedCollection(value)
	switch collection := value.(type) {
	case []any:
		return &TraceShape{Kind: "list", Length: len(collection), ElementType: traceElementType(collection)}
	case tupleValue:
		return &TraceShape{Kind: "tuple", Length: len(collection), ElementType: traceElementType([]any(collection))}
	case setValue:
		return &TraceShape{Kind: "set", Length: len(collection), ElementType: traceElementType([]any(collection))}
	case map[string]any:
		values := make([]any, 0, len(collection))
		for _, item := range collection {
			values = append(values, item)
		}
		return &TraceShape{
			Kind:      "dictionary",
			Length:    len(collection),
			KeyType:   "text",
			ValueType: traceElementType(values),
		}
	default:
		return nil
	}
}

func traceElementType(values []any) string {
	if len(values) == 0 {
		return "unknown"
	}
	elementType := typeName(values[0])
	for _, value := range values[1:] {
		if typeName(value) != elementType {
			return "mixed"
		}
	}
	return elementType
}

func traceValuePreview(value any) string {
	value = unwrapShapedCollection(value)
	switch value := value.(type) {
	case nil, bool, float64, int, int64:
		return display(value)
	case string:
		quoted := strconv.Quote(value)
		return truncateTracePreview(quoted)
	case []any:
		return fmt.Sprintf("<list: %d items>", len(value))
	case tupleValue:
		return fmt.Sprintf("<tuple: %d items>", len(value))
	case setValue:
		return fmt.Sprintf("<set: %d items>", len(value))
	case map[string]any:
		return fmt.Sprintf("<dictionary: %d entries>", len(value))
	case *userFunction:
		return "<function " + value.name + ">"
	case *userClass:
		return "<class " + value.name + ">"
	case *userInstance:
		return "<" + value.class.name + " instance>"
	case pythonModule:
		return "<Python module " + value.name + ">"
	case javascriptModule:
		return "<JavaScript module " + value.name + ">"
	case pythonFunction:
		return "<Python function " + value.module + "." + value.name + ">"
	case javascriptFunction:
		return "<JavaScript function " + value.module + "." + value.name + ">"
	default:
		return "<" + typeName(value) + ">"
	}
}

func truncateTracePreview(value string) string {
	runes := []rune(value)
	if len(runes) <= maxTracePreviewRunes {
		return value
	}
	return string(runes[:maxTracePreviewRunes]) + "…"
}

func (s *TraceSink) emitRunError(err error, filename string) error {
	event := TraceEvent{
		Type:     "run.error",
		Filename: filename,
		Error:    err.Error(),
	}
	var located *Error
	if errors.As(err, &located) {
		event.ErrorKind = located.Kind
		if event.ErrorKind == "" {
			event.ErrorKind = "RuntimeError"
		}
		if located.Filename != "" {
			event.Filename = located.Filename
		}
		event.Line = located.Line
		event.Column = located.Column
	} else {
		event.ErrorKind = "RuntimeError"
	}
	return s.Emit(event)
}

func runWithTrace(source, filename string, input io.Reader, writer io.Writer, options TraceOptions) error {
	sink, err := NewTraceSink(writer, options)
	if err != nil {
		return err
	}
	if err := sink.Emit(TraceEvent{Type: "run.started", Filename: filename}); err != nil {
		return err
	}

	output := traceOutputWriter{sink: sink}
	r := newRuntime(filename, input, output, DefaultExecutionLimits())
	r.traceSink = sink
	session := &Session{runtime: r}
	defer session.Close()
	runErr := session.Exec(source, filename)
	if runErr != nil {
		_ = sink.emitRunError(runErr, filename)
	}
	writeErr := sink.finish(runErr == nil)
	if writeErr != nil {
		if runErr != nil {
			return errors.Join(runErr, writeErr)
		}
		return writeErr
	}
	return runErr
}
