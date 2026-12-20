package tell

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// ExplainDocument is the versioned v1 output produced by ExplainSource/ExplainFile.
type ExplainDocument struct {
	Version     int               `json:"v"`
	Filename    string            `json:"filename"`
	Summary     ExplainSummary    `json:"summary"`
	Imports     []ExplainImport   `json:"imports,omitempty"`
	Bindings    []ExplainBinding  `json:"bindings,omitempty"`
	Functions   []ExplainFunction `json:"functions,omitempty"`
	Classes     []ExplainClass    `json:"classes,omitempty"`
	CallGraph   []ExplainCallEdge `json:"call_graph,omitempty"`
	Walkthrough []string          `json:"walkthrough,omitempty"`
	Notes       []string          `json:"notes,omitempty"`
	Doctests    int               `json:"doctest_count,omitempty"`
	Trace       *ExplainTrace     `json:"trace,omitempty"`
}

type ExplainSummary struct {
	Statements int `json:"statements"`
	Variables  int `json:"variables"`
	Constants  int `json:"constants"`
	Functions  int `json:"functions"`
	Classes    int `json:"classes"`
	Imports    int `json:"imports"`
	Checks     int `json:"checks"`
	Contracts  int `json:"contracts"`
}

type ExplainImport struct {
	Kind   string `json:"kind"`
	Module string `json:"module"`
	Alias  string `json:"alias"`
	Line   int    `json:"line"`
}

type ExplainBinding struct {
	Name       string `json:"name"`
	Constant   bool   `json:"constant,omitempty"`
	Annotation string `json:"annotation,omitempty"`
	Line       int    `json:"line"`
}

type ExplainFunction struct {
	Name       string   `json:"name"`
	Parameters []string `json:"parameters,omitempty"`
	ReturnType string   `json:"return_type,omitempty"`
	Requires   []string `json:"requires,omitempty"`
	Ensures    []string `json:"ensures,omitempty"`
	Calls      []string `json:"calls,omitempty"`
	Behaviors  []string `json:"behaviors,omitempty"`
	Line       int      `json:"line"`
}

type ExplainClass struct {
	Name        string   `json:"name"`
	Base        string   `json:"base,omitempty"`
	Fields      []string `json:"fields,omitempty"`
	Methods     []string `json:"methods,omitempty"`
	Constructor bool     `json:"has_constructor,omitempty"`
	Line        int      `json:"line"`
}

type ExplainCallEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type ExplainTrace struct {
	Success    bool                   `json:"success"`
	EventCount int                    `json:"event_count"`
	Stdout     string                 `json:"stdout,omitempty"`
	Hotspots   []ExplainHotspot       `json:"hotspots,omitempty"`
	Error      *ExplainErrorNarrative `json:"error,omitempty"`
}

type ExplainHotspot struct {
	Line   int    `json:"line"`
	Count  int    `json:"count"`
	Source string `json:"source,omitempty"`
}

type ExplainErrorNarrative struct {
	Error       string         `json:"error"`
	ErrorKind   string         `json:"error_kind,omitempty"`
	Filename    string         `json:"filename,omitempty"`
	Line        int            `json:"line,omitempty"`
	Column      int            `json:"column,omitempty"`
	RecentSteps []string       `json:"recent_steps,omitempty"`
	Bindings    []TraceBinding `json:"bindings,omitempty"`
	Hints       []string       `json:"hints,omitempty"`
}

// ExplainFile reads filename and generates a plain-English explanation document.
func ExplainFile(filename string) (*ExplainDocument, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	return ExplainSource(string(data), filename)
}

// ExplainSource parses Tell source without executing it and builds a structured explanation.
func ExplainSource(source, filename string) (*ExplainDocument, error) {
	nodes, err := parse(source, filename)
	if err != nil {
		return nil, err
	}
	doc := &ExplainDocument{
		Version:  1,
		Filename: filename,
		Doctests: len(DiscoverDoctests(source, filename)),
	}
	hasFileIO := false
	hasForeign := false
	callEdgeSeen := map[string]bool{}
	addEdge := func(from, to string) {
		if from == "" || to == "" {
			return
		}
		key := from + "->" + to
		if !callEdgeSeen[key] {
			callEdgeSeen[key] = true
			doc.CallGraph = append(doc.CallGraph, ExplainCallEdge{From: from, To: to})
		}
	}

	var walkCount func([]node)
	walkCount = func(items []node) {
		for _, item := range items {
			doc.Summary.Statements++
			if item.kind == "statement" && item.simple != nil {
				switch item.simple.kind {
				case "check":
					doc.Summary.Checks++
				case "requires", "ensures":
					doc.Summary.Contracts++
				case "read_file", "write_file", "append_file":
					hasFileIO = true
				case "import_python", "import_javascript":
					hasForeign = true
				}
			}
			walkCount(item.body)
			walkCount(item.otherwise)
			walkCount(item.handler)
		}
	}
	walkCount(nodes)

	for _, stmt := range nodes {
		switch stmt.kind {
		case "function":
			fn := summarizeFunction(stmt)
			doc.Functions = append(doc.Functions, fn)
			doc.Summary.Functions++
			for _, callee := range fn.Calls {
				addEdge(fn.Name, callee)
			}
			doc.Walkthrough = append(doc.Walkthrough, formatFunctionStep(fn))
		case "class":
			cls := summarizeClass(stmt)
			doc.Classes = append(doc.Classes, cls)
			doc.Summary.Classes++
			doc.Walkthrough = append(doc.Walkthrough, formatClassStep(cls))
		case "if":
			doc.Walkthrough = append(doc.Walkthrough, fmt.Sprintf("Line %d: Branch when %s.", stmt.line, stmt.condition))
		case "while":
			doc.Walkthrough = append(doc.Walkthrough, fmt.Sprintf("Line %d: Loop while %s.", stmt.line, stmt.condition))
		case "repeat":
			doc.Walkthrough = append(doc.Walkthrough, fmt.Sprintf("Line %d: Repeat %s times.", stmt.line, stmt.condition))
		case "for":
			doc.Walkthrough = append(doc.Walkthrough, fmt.Sprintf("Line %d: Iterate %s over %s.", stmt.line, stmt.name, stmt.condition))
		case "try":
			doc.Walkthrough = append(doc.Walkthrough, fmt.Sprintf("Line %d: Attempt guarded block with error handler.", stmt.line))
		case "statement":
			if stmt.simple != nil {
				switch stmt.simple.kind {
				case "import_module":
					doc.Imports = append(doc.Imports, ExplainImport{Kind: "tell", Module: stmt.simple.source, Alias: firstString(stmt.simple.names), Line: stmt.line})
					doc.Summary.Imports++
				case "import_library":
					doc.Imports = append(doc.Imports, ExplainImport{Kind: "stdlib", Module: stmt.simple.source, Alias: firstString(stmt.simple.names), Line: stmt.line})
					doc.Summary.Imports++
				case "import_python":
					doc.Imports = append(doc.Imports, ExplainImport{Kind: "python", Module: stmt.simple.source, Alias: firstString(stmt.simple.names), Line: stmt.line})
					doc.Summary.Imports++
				case "import_javascript":
					doc.Imports = append(doc.Imports, ExplainImport{Kind: "javascript", Module: stmt.simple.source, Alias: firstString(stmt.simple.names), Line: stmt.line})
					doc.Summary.Imports++
				case "let":
					for _, name := range stmt.simple.names {
						doc.Bindings = append(doc.Bindings, ExplainBinding{
							Name:       name,
							Constant:   stmt.simple.constant,
							Annotation: stmt.simple.annotation,
							Line:       stmt.line,
						})
						if stmt.simple.constant {
							doc.Summary.Constants++
						} else {
							doc.Summary.Variables++
						}
					}
				}
				calls := collectStatementCalls(stmt)
				for _, callee := range calls {
					addEdge("<top-level>", callee)
				}
			}
			doc.Walkthrough = append(doc.Walkthrough, describeStatement(stmt))
		}
	}

	if hasFileIO {
		doc.Notes = append(doc.Notes, "Performs filesystem I/O; consider running with --sandbox --allow-read/--allow-write for untrusted inputs.")
	}
	if hasForeign {
		doc.Notes = append(doc.Notes, "Uses Python or JavaScript interoperability bridges; inspect signatures with `tell xray`.")
	}
	if doc.Summary.Checks == 0 && doc.Doctests == 0 && doc.Summary.Functions > 0 {
		doc.Notes = append(doc.Notes, "No `Check that` assertions or `# Example:` doctests detected yet.")
	}
	for _, fn := range doc.Functions {
		for _, callee := range fn.Calls {
			if callee == fn.Name {
				doc.Notes = append(doc.Notes, fmt.Sprintf("Function %q calls itself recursively.", fn.Name))
				break
			}
		}
	}
	return doc, nil
}

// AttachTraceExplanation parses Glassline v1 JSONL trace events and attaches
// runtime hotspots and an error narrative when the run failed.
func AttachTraceExplanation(doc *ExplainDocument, traceJSONL []byte) error {
	if doc == nil {
		return fmt.Errorf("explanation document must not be nil")
	}
	scanner := bufio.NewScanner(bytes.NewReader(traceJSONL))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	trace := &ExplainTrace{Success: true}
	var stdout strings.Builder
	type lineStat struct {
		count  int
		source string
	}
	hotspots := map[int]*lineStat{}
	recentSteps := make([]string, 0, 8)
	var lastErrorEvent *TraceEvent
	var lastBindings []TraceBinding

	for scanner.Scan() {
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		var event TraceEvent
		if err := json.Unmarshal(raw, &event); err != nil {
			return fmt.Errorf("invalid trace JSONL record on event %d: %w", trace.EventCount+1, err)
		}
		trace.EventCount++
		switch event.Type {
		case "stdout":
			stdout.WriteString(event.Text)
		case "statement":
			if event.Line > 0 {
				stat, exists := hotspots[event.Line]
				if !exists {
					stat = &lineStat{source: event.Statement}
					hotspots[event.Line] = stat
				}
				stat.count++
			}
			step := fmt.Sprintf("line %d: %s", event.Line, event.Statement)
			if len(recentSteps) >= 8 {
				recentSteps = append(recentSteps[1:], step)
			} else {
				recentSteps = append(recentSteps, step)
			}
			if len(event.Bindings) > 0 {
				lastBindings = event.Bindings
			}
			if event.Error != "" {
				copied := event
				lastErrorEvent = &copied
			}
		case "run.finished":
			if event.Success != nil && !*event.Success {
				trace.Success = false
			}
			if event.Error != "" && lastErrorEvent == nil {
				copied := event
				lastErrorEvent = &copied
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	trace.Stdout = stdout.String()

	list := make([]ExplainHotspot, 0, len(hotspots))
	for line, stat := range hotspots {
		list = append(list, ExplainHotspot{Line: line, Count: stat.count, Source: stat.source})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Count != list[j].Count {
			return list[i].Count > list[j].Count
		}
		return list[i].Line < list[j].Line
	})
	if len(list) > 5 {
		list = list[:5]
	}
	trace.Hotspots = list

	if !trace.Success || lastErrorEvent != nil {
		trace.Success = false
		narrative := &ExplainErrorNarrative{
			RecentSteps: recentSteps,
			Bindings:    lastBindings,
		}
		if lastErrorEvent != nil {
			narrative.Error = lastErrorEvent.Error
			narrative.ErrorKind = lastErrorEvent.ErrorKind
			narrative.Filename = lastErrorEvent.Filename
			narrative.Line = lastErrorEvent.Line
			narrative.Column = lastErrorEvent.Column
			narrative.Hints = errorHintsFor(lastErrorEvent.Error, lastErrorEvent.ErrorKind)
		}
		trace.Error = narrative
	}
	doc.Trace = trace
	return nil
}

// RenderExplanation formats an ExplainDocument as clear plain-English text.
func RenderExplanation(doc *ExplainDocument) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Explanation for %s\n", doc.Filename)
	fmt.Fprintf(&b, "Summary: %d statement(s), %d function(s), %d class(es), %d import(s), %d variable(s), %d constant(s), %d check(s), %d contract(s)",
		doc.Summary.Statements, doc.Summary.Functions, doc.Summary.Classes, doc.Summary.Imports,
		doc.Summary.Variables, doc.Summary.Constants, doc.Summary.Checks, doc.Summary.Contracts)
	if doc.Doctests > 0 {
		fmt.Fprintf(&b, ", %d doctest(s)", doc.Doctests)
	}
	b.WriteString("\n")
	if len(doc.Imports) > 0 {
		b.WriteString("\nImports:\n")
		for _, imp := range doc.Imports {
			fmt.Fprintf(&b, "  - [%s] %s as %s (line %d)\n", imp.Kind, imp.Module, imp.Alias, imp.Line)
		}
	}
	if len(doc.Functions) > 0 {
		b.WriteString("\nFunctions:\n")
		for _, fn := range doc.Functions {
			fmt.Fprintf(&b, "  - %s\n", formatFunctionStep(fn))
			if len(fn.Requires) > 0 {
				fmt.Fprintf(&b, "      Requires: %s\n", strings.Join(fn.Requires, "; "))
			}
			if len(fn.Ensures) > 0 {
				fmt.Fprintf(&b, "      Ensures: %s\n", strings.Join(fn.Ensures, "; "))
			}
			if len(fn.Calls) > 0 {
				fmt.Fprintf(&b, "      Calls: %s\n", strings.Join(fn.Calls, ", "))
			}
		}
	}
	if len(doc.Classes) > 0 {
		b.WriteString("\nClasses:\n")
		for _, cls := range doc.Classes {
			fmt.Fprintf(&b, "  - %s\n", formatClassStep(cls))
		}
	}
	if len(doc.Walkthrough) > 0 {
		b.WriteString("\nWalkthrough:\n")
		for _, step := range doc.Walkthrough {
			fmt.Fprintf(&b, "  - %s\n", step)
		}
	}
	if len(doc.Notes) > 0 {
		b.WriteString("\nNotes:\n")
		for _, note := range doc.Notes {
			fmt.Fprintf(&b, "  - %s\n", note)
		}
	}
	if doc.Trace != nil {
		b.WriteString("\nExecution Trace:\n")
		outcome := "succeeded"
		if !doc.Trace.Success {
			outcome = "failed"
		}
		fmt.Fprintf(&b, "  Outcome: %s (%d events)\n", outcome, doc.Trace.EventCount)
		if len(doc.Trace.Hotspots) > 0 {
			b.WriteString("  Hotspots:\n")
			for _, spot := range doc.Trace.Hotspots {
				fmt.Fprintf(&b, "    - line %d (%dx): %s\n", spot.Line, spot.Count, spot.Source)
			}
		}
		if doc.Trace.Error != nil {
			errInfo := doc.Trace.Error
			b.WriteString("  Error Narrative:\n")
			fmt.Fprintf(&b, "    What failed: %s", errInfo.Error)
			if errInfo.ErrorKind != "" {
				fmt.Fprintf(&b, " [%s]", errInfo.ErrorKind)
			}
			if errInfo.Line > 0 {
				fmt.Fprintf(&b, " at line %d, col %d", errInfo.Line, errInfo.Column)
			}
			b.WriteString("\n")
			if len(errInfo.RecentSteps) > 0 {
				b.WriteString("    Steps leading up:\n")
				for _, step := range errInfo.RecentSteps {
					fmt.Fprintf(&b, "      > %s\n", step)
				}
			}
			if len(errInfo.Hints) > 0 {
				b.WriteString("    Suggestions:\n")
				for _, hint := range errInfo.Hints {
					fmt.Fprintf(&b, "      * %s\n", hint)
				}
			}
		}
	}
	return b.String()
}

func summarizeFunction(stmt node) ExplainFunction {
	fn := ExplainFunction{
		Name:       stmt.name,
		Parameters: append([]string(nil), stmt.params...),
		ReturnType: stmt.returnType,
		Line:       stmt.line,
	}
	behaviorSet := map[string]bool{}
	callSet := map[string]bool{}
	var walk func([]node)
	walk = func(items []node) {
		for _, item := range items {
			switch item.kind {
			case "if":
				behaviorSet["branches"] = true
			case "while", "repeat", "for":
				behaviorSet["loops"] = true
			case "try":
				behaviorSet["handles errors"] = true
			case "statement":
				if item.simple != nil {
					switch item.simple.kind {
					case "requires":
						fn.Requires = append(fn.Requires, item.simple.source)
					case "ensures":
						fn.Ensures = append(fn.Ensures, item.simple.source)
					case "return":
						behaviorSet["returns a value"] = true
					case "print":
						behaviorSet["prints output"] = true
					case "raise":
						behaviorSet["raises errors"] = true
					case "read_file", "write_file", "append_file":
						behaviorSet["uses files"] = true
					case "pipeline":
						behaviorSet["transforms collections"] = true
					}
					for _, callee := range collectStatementCalls(item) {
						callSet[callee] = true
					}
				}
			}
			walk(item.body)
			walk(item.otherwise)
			walk(item.handler)
		}
	}
	walk(stmt.body)
	for name := range callSet {
		fn.Calls = append(fn.Calls, name)
	}
	sort.Strings(fn.Calls)
	for b := range behaviorSet {
		fn.Behaviors = append(fn.Behaviors, b)
	}
	sort.Strings(fn.Behaviors)
	return fn
}

func summarizeClass(stmt node) ExplainClass {
	cls := ExplainClass{Name: stmt.name, Base: stmt.base, Line: stmt.line}
	fieldSet := map[string]bool{}
	for _, member := range stmt.body {
		if member.kind == "constructor" {
			cls.Constructor = true
		} else if member.kind == "function" {
			cls.Methods = append(cls.Methods, member.name)
		}
		var scan func([]node)
		scan = func(items []node) {
			for _, item := range items {
				if item.kind == "statement" && item.simple != nil && item.simple.kind == "remember_field" && len(item.simple.names) > 0 {
					fieldSet[item.simple.names[0]] = true
				}
				scan(item.body)
				scan(item.otherwise)
				scan(item.handler)
			}
		}
		scan(member.body)
	}
	for f := range fieldSet {
		cls.Fields = append(cls.Fields, f)
	}
	sort.Strings(cls.Fields)
	sort.Strings(cls.Methods)
	return cls
}

func formatFunctionStep(fn ExplainFunction) string {
	sig := fmt.Sprintf("Line %d: Define function %s(%s)", fn.Line, fn.Name, strings.Join(fn.Parameters, ", "))
	if fn.ReturnType != "" {
		sig += " out " + fn.ReturnType
	}
	if len(fn.Behaviors) > 0 {
		sig += " — " + strings.Join(fn.Behaviors, ", ")
	}
	return sig + "."
}

func formatClassStep(cls ExplainClass) string {
	desc := fmt.Sprintf("Line %d: Define class %s", cls.Line, cls.Name)
	if cls.Base != "" {
		desc += " based on " + cls.Base
	}
	var parts []string
	if cls.Constructor {
		parts = append(parts, "constructor")
	}
	if len(cls.Fields) > 0 {
		parts = append(parts, "fields: "+strings.Join(cls.Fields, ", "))
	}
	if len(cls.Methods) > 0 {
		parts = append(parts, "methods: "+strings.Join(cls.Methods, ", "))
	}
	if len(parts) > 0 {
		desc += " (" + strings.Join(parts, "; ") + ")"
	}
	return desc + "."
}

func describeStatement(stmt node) string {
	if stmt.simple == nil {
		return fmt.Sprintf("Line %d: Execute %s.", stmt.line, stmt.text)
	}
	switch stmt.simple.kind {
	case "let":
		kind := "variable"
		if stmt.simple.constant {
			kind = "constant"
		}
		desc := fmt.Sprintf("Line %d: Declare %s %s", stmt.line, kind, strings.Join(stmt.simple.names, ", "))
		if stmt.simple.annotation != "" {
			desc += " as " + stmt.simple.annotation
		}
		return desc + "."
	case "set":
		return fmt.Sprintf("Line %d: Update %s.", stmt.line, strings.Join(stmt.simple.names, ", "))
	case "print":
		return fmt.Sprintf("Line %d: Display %s.", stmt.line, stmt.simple.source)
	case "check":
		return fmt.Sprintf("Line %d: Assert that %s.", stmt.line, stmt.simple.source)
	case "pipeline":
		if stmt.simple.pipeline != nil {
			target := ""
			if stmt.simple.pipeline.targetVar != "" {
				target = " and store in " + stmt.simple.pipeline.targetVar
			} else if stmt.simple.pipeline.terminal != "" {
				target = " and " + stmt.simple.pipeline.terminal
			}
			return fmt.Sprintf("Line %d: Run %d-stage pipeline on %s%s.", stmt.line, len(stmt.simple.pipeline.stages), stmt.simple.pipeline.sourceText, target)
		}
	case "requires":
		return fmt.Sprintf("Line %d: Precondition requires %s.", stmt.line, stmt.simple.source)
	case "ensures":
		return fmt.Sprintf("Line %d: Postcondition ensures %s.", stmt.line, stmt.simple.source)
	}
	return fmt.Sprintf("Line %d: %s.", stmt.line, stmt.text)
}

func collectStatementCalls(stmt node) []string {
	if stmt.simple == nil {
		return nil
	}
	seen := map[string]bool{}
	collectExprCalls(stmt.simple.expression, seen)
	collectExprCalls(stmt.simple.target, seen)
	if stmt.simple.pipeline != nil {
		collectExprCalls(stmt.simple.pipeline.source, seen)
		for _, stage := range stmt.simple.pipeline.stages {
			collectExprCalls(stage.expr, seen)
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func collectExprCalls(expr expression, out map[string]bool) {
	if expr == nil {
		return
	}
	switch x := expr.(type) {
	case callExpression:
		if name, ok := x.callee.(nameExpression); ok {
			out[name.name] = true
		} else if member, ok := x.callee.(memberExpression); ok {
			if base, ok := member.value.(nameExpression); ok {
				out[base.name+"."+member.member] = true
			}
		}
		collectExprCalls(x.callee, out)
		for _, arg := range x.args {
			collectExprCalls(arg.value, out)
		}
	case unaryExpression:
		collectExprCalls(x.operand, out)
	case binaryExpression:
		collectExprCalls(x.left, out)
		collectExprCalls(x.right, out)
	case conditionalExpression:
		collectExprCalls(x.condition, out)
		collectExprCalls(x.consequent, out)
		collectExprCalls(x.alternative, out)
	case listExpression:
		for _, item := range x.items {
			collectExprCalls(item, out)
		}
	case tupleExpression:
		for _, item := range x.items {
			collectExprCalls(item, out)
		}
	case setExpression:
		for _, item := range x.items {
			collectExprCalls(item, out)
		}
	case dictionaryExpression:
		for i := range x.keys {
			collectExprCalls(x.keys[i], out)
			if i < len(x.values) {
				collectExprCalls(x.values[i], out)
			}
		}
	case comprehensionExpression:
		collectExprCalls(x.iterable, out)
		collectExprCalls(x.filter, out)
		collectExprCalls(x.element, out)
	case memberExpression:
		collectExprCalls(x.value, out)
	case indexExpression:
		collectExprCalls(x.value, out)
		collectExprCalls(x.index, out)
		collectExprCalls(x.start, out)
		collectExprCalls(x.end, out)
		collectExprCalls(x.step, out)
	}
}

func errorHintsFor(message, kind string) []string {
	low := strings.ToLower(message)
	var hints []string
	if strings.Contains(low, "division by zero") || strings.Contains(low, "divide by zero") {
		hints = append(hints, "Check that the divisor is not 0 before dividing (or add a `Requires divisor is not equal to 0.` contract).")
	}
	if strings.Contains(low, "i don't know what") || strings.Contains(low, "undefined") {
		hints = append(hints, "Declare the variable or function with `Let` / `To` before using it, or check for typos.")
	}
	if strings.Contains(low, "type mismatch") || strings.Contains(low, "shape mismatch") {
		hints = append(hints, "Verify the value matches its declared annotation (`number`, `text`, `boolean`, `list of ...`, or class name).")
	}
	if strings.Contains(low, "precondition failed") || strings.Contains(low, "postcondition failed") || kind == "ContractError" {
		hints = append(hints, "A function `Requires`/`Ensures` contract rejected invalid input or output values.")
	}
	if strings.Contains(low, "sandbox denied") || kind == "PermissionError" {
		hints = append(hints, "Pass the matching capability flag (`--allow-read`, `--allow-write`, `--allow-python`, `--allow-js`, or `--allow-foreign`).")
	}
	if strings.Contains(low, "timed out") || kind == "TimeoutError" {
		hints = append(hints, "Check for infinite loops or increase `--timeout`.")
	}
	if strings.Contains(low, "out of range") {
		hints = append(hints, "Verify the collection length with `len(...)` before indexing.")
	}
	if strings.Contains(low, "maximum function call depth") {
		hints = append(hints, "Ensure recursive functions have a reachable base case, or adjust `--max-call-depth`.")
	}
	if strings.Contains(low, "exceeded the configured limit") {
		hints = append(hints, "Make sure the loop condition advances toward termination, or adjust `--max-loop-iterations`.")
	}
	if len(hints) == 0 {
		hints = append(hints, "Inspect the recent steps and bindings above to trace how the failing state was reached.")
	}
	return hints
}

func firstString(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}
