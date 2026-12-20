package tell

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// LintDiagnostic is one structured static-analysis finding.
type LintDiagnostic struct {
	Rule       string `json:"rule"`
	Severity   string `json:"severity"` // "error", "warning", "info"
	Filename   string `json:"filename"`
	Line       int    `json:"line"`
	Column     int    `json:"column"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion,omitempty"`
}

// LintDocument is the versioned v1 JSON report produced by LintSource/LintFile.
type LintDocument struct {
	Version      int              `json:"v"`
	Filename     string           `json:"filename"`
	Diagnostics  []LintDiagnostic `json:"diagnostics"`
	ErrorCount   int              `json:"error_count"`
	WarningCount int              `json:"warning_count"`
	InfoCount    int              `json:"info_count"`
}

// DocumentSymbol describes a named Tell declaration for LSP outlines and hover.
type DocumentSymbol struct {
	Name     string           `json:"name"`
	Kind     string           `json:"kind"` // "function", "class", "constructor", "method", "constant", "variable"
	Detail   string           `json:"detail,omitempty"`
	Line     int              `json:"line"`
	Column   int              `json:"column"`
	EndLine  int              `json:"end_line"`
	Children []DocumentSymbol `json:"children,omitempty"`
}

var lintLineColRE = regexp.MustCompile(`^.*:(\d+):(\d+):\s*(.*)$`)

// LintFile reads filename and runs Tell static lint rules.
func LintFile(filename string) (*LintDocument, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	return LintSource(string(data), filename), nil
}

// LintSource validates syntax, types, formatting, and static hygiene rules.
func LintSource(source, filename string) *LintDocument {
	doc := &LintDocument{
		Version:     1,
		Filename:    filename,
		Diagnostics: []LintDiagnostic{},
	}
	add := func(d LintDiagnostic) {
		if d.Filename == "" {
			d.Filename = filename
		}
		if d.Line < 1 {
			d.Line = 1
		}
		if d.Column < 1 {
			d.Column = 1
		}
		doc.Diagnostics = append(doc.Diagnostics, d)
		switch d.Severity {
		case "error":
			doc.ErrorCount++
		case "warning":
			doc.WarningCount++
		default:
			doc.InfoCount++
		}
	}

	nodes, err := parse(source, filename)
	if err != nil {
		line, col, msg := parseDiagnosticLocation(err)
		add(LintDiagnostic{
			Rule:     "TELL001",
			Severity: "error",
			Line:     line,
			Column:   col,
			Message:  msg,
		})
		return doc
	}

	if typeErr := analyzeBytecodeSemantics(nodes, filename); typeErr != nil {
		line, col, msg := parseDiagnosticLocation(typeErr)
		add(LintDiagnostic{
			Rule:     "TELL002",
			Severity: "error",
			Line:     line,
			Column:   col,
			Message:  msg,
		})
	}

	if formatted, fmtErr := Format(source, filename); fmtErr == nil && formatted != source {
		add(LintDiagnostic{
			Rule:       "TELL009",
			Severity:   "info",
			Line:       1,
			Column:     1,
			Message:    "file formatting differs from `tell format`",
			Suggestion: "Run `tell format " + filename + "` to normalize indentation.",
		})
	}

	lintBlock(nodes, map[string]bool{}, false, add)

	sort.SliceStable(doc.Diagnostics, func(i, j int) bool {
		if doc.Diagnostics[i].Line != doc.Diagnostics[j].Line {
			return doc.Diagnostics[i].Line < doc.Diagnostics[j].Line
		}
		return doc.Diagnostics[i].Column < doc.Diagnostics[j].Column
	})
	return doc
}

func lintBlock(nodes []node, outerDeclared map[string]bool, inFunction bool, add func(LintDiagnostic)) {
	declared := make(map[string]int) // name -> line
	seenFunctions := make(map[string]int)
	seenClasses := make(map[string]int)
	used := make(map[string]bool)
	collectUsedInNodes(nodes, used)

	terminated := false
	for _, stmt := range nodes {
		if terminated {
			add(LintDiagnostic{
				Rule:       "TELL006",
				Severity:   "warning",
				Line:       stmt.line,
				Column:     stmt.column,
				Message:    "unreachable statement after terminating control flow",
				Suggestion: "Remove this statement or move it before `Give back`, `Raise`, `break`, or `continue`.",
			})
			terminated = false
		}
		switch stmt.kind {
		case "if":
			if len(stmt.body) == 0 {
				add(LintDiagnostic{Rule: "TELL005", Severity: "warning", Line: stmt.line, Column: stmt.column, Message: "empty `If` block"})
			}
			merged := cloneBoolMap(outerDeclared)
			for name := range declared {
				merged[name] = true
			}
			lintBlock(stmt.body, merged, inFunction, add)
			lintBlock(stmt.otherwise, merged, inFunction, add)
		case "while", "repeat", "for":
			if len(stmt.body) == 0 {
				add(LintDiagnostic{Rule: "TELL005", Severity: "warning", Line: stmt.line, Column: stmt.column, Message: fmt.Sprintf("empty `%s` loop body", stmt.kind)})
			}
			merged := cloneBoolMap(outerDeclared)
			for name := range declared {
				merged[name] = true
			}
			lintBlock(stmt.body, merged, inFunction, add)
		case "try":
			if len(stmt.body) == 0 {
				add(LintDiagnostic{Rule: "TELL005", Severity: "warning", Line: stmt.line, Column: stmt.column, Message: "empty `Try` block"})
			}
			merged := cloneBoolMap(outerDeclared)
			for name := range declared {
				merged[name] = true
			}
			lintBlock(stmt.body, merged, inFunction, add)
			lintBlock(stmt.handler, merged, inFunction, add)
		case "function":
			if prev, exists := seenFunctions[stmt.name]; exists {
				add(LintDiagnostic{
					Rule:     "TELL007",
					Severity: "warning",
					Line:     stmt.line,
					Column:   stmt.column,
					Message:  fmt.Sprintf("duplicate function %q (previously defined on line %d)", stmt.name, prev),
				})
			} else {
				seenFunctions[stmt.name] = stmt.line
			}
			if len(stmt.body) == 0 {
				add(LintDiagnostic{Rule: "TELL005", Severity: "warning", Line: stmt.line, Column: stmt.column, Message: fmt.Sprintf("empty function %q", stmt.name)})
			}
			if len(stmt.body) > 40 {
				add(LintDiagnostic{
					Rule:       "TELL010",
					Severity:   "info",
					Line:       stmt.line,
					Column:     stmt.column,
					Message:    fmt.Sprintf("function %q has %d top-level statements", stmt.name, len(stmt.body)),
					Suggestion: "Consider splitting large functions into smaller focused helpers.",
				})
			}
			fnOuter := cloneBoolMap(outerDeclared)
			for name := range declared {
				fnOuter[name] = true
			}
			fnUsed := make(map[string]bool)
			collectUsedInNodes(stmt.body, fnUsed)
			for _, param := range stmt.params {
				name, _, _, _, ok := parameterParts(param)
				if !ok || strings.HasPrefix(name, "_") {
					continue
				}
				if !fnUsed[name] {
					add(LintDiagnostic{
						Rule:       "TELL003",
						Severity:   "warning",
						Line:       stmt.line,
						Column:     stmt.column,
						Message:    fmt.Sprintf("parameter %q in function %q is never used", name, stmt.name),
						Suggestion: fmt.Sprintf("Prefix with `_` (e.g. `_%s`) if it is intentionally unused.", name),
					})
				}
				if fnOuter[name] {
					add(LintDiagnostic{
						Rule:     "TELL004",
						Severity: "warning",
						Line:     stmt.line,
						Column:   stmt.column,
						Message:  fmt.Sprintf("parameter %q shadows an outer variable", name),
					})
				}
			}
			lintBlock(stmt.body, fnOuter, true, add)
		case "class":
			if prev, exists := seenClasses[stmt.name]; exists {
				add(LintDiagnostic{
					Rule:     "TELL007",
					Severity: "warning",
					Line:     stmt.line,
					Column:   stmt.column,
					Message:  fmt.Sprintf("duplicate class %q (previously defined on line %d)", stmt.name, prev),
				})
			} else {
				seenClasses[stmt.name] = stmt.line
			}
			for _, member := range stmt.body {
				lintBlock(member.body, outerDeclared, true, add)
			}
		case "statement":
			if stmt.simple == nil {
				continue
			}
			switch stmt.simple.kind {
			case "let":
				for _, name := range stmt.simple.names {
					if strings.HasPrefix(name, "_") {
						continue
					}
					if outerDeclared[name] {
						add(LintDiagnostic{
							Rule:     "TELL004",
							Severity: "warning",
							Line:     stmt.line,
							Column:   stmt.column,
							Message:  fmt.Sprintf("variable %q shadows an outer binding", name),
						})
					}
					declared[name] = stmt.line
				}
			case "import_python", "import_javascript":
				add(LintDiagnostic{
					Rule:       "TELL008",
					Severity:   "info",
					Line:       stmt.line,
					Column:     stmt.column,
					Message:    fmt.Sprintf("foreign bridge import %q runs outside Tell's native type system", stmt.simple.source),
					Suggestion: "Run `tell xray --strict-types` to verify foreign function signatures.",
				})
			case "return", "raise", "break", "continue":
				terminated = true
			case "pipeline":
				if stmt.simple.pipeline != nil && stmt.simple.pipeline.terminal == "return" {
					terminated = true
				}
			}
		}
	}

	if inFunction {
		for name, line := range declared {
			if !used[name] {
				add(LintDiagnostic{
					Rule:       "TELL003",
					Severity:   "warning",
					Line:       line,
					Column:     1,
					Message:    fmt.Sprintf("local variable %q is never used", name),
					Suggestion: fmt.Sprintf("Remove %q or prefix it with `_`.", name),
				})
			}
		}
	}
}

func collectUsedInNodes(nodes []node, used map[string]bool) {
	for _, stmt := range nodes {
		if stmt.conditionExpr != nil {
			collectUsedInExpr(stmt.conditionExpr, used)
		}
		if stmt.kind == "statement" && stmt.simple != nil {
			collectUsedInExpr(stmt.simple.expression, used)
			collectUsedInExpr(stmt.simple.target, used)
			if stmt.simple.kind == "add" || stmt.simple.kind == "remove" || stmt.simple.kind == "set" {
				for _, name := range stmt.simple.names {
					used[name] = true
				}
			}
			if stmt.simple.pipeline != nil {
				collectUsedInExpr(stmt.simple.pipeline.source, used)
				for _, stage := range stmt.simple.pipeline.stages {
					collectUsedInExpr(stage.expr, used)
				}
			}
		}
		collectUsedInNodes(stmt.body, used)
		collectUsedInNodes(stmt.otherwise, used)
		collectUsedInNodes(stmt.handler, used)
	}
}

func collectUsedInExpr(expr expression, used map[string]bool) {
	if expr == nil {
		return
	}
	switch x := expr.(type) {
	case literalExpression:
		if x.token.kind == "string" {
			for _, match := range interpolation.FindAllStringSubmatch(x.token.text, -1) {
				if len(match) < 2 {
					continue
				}
				if parsed, err := parseTellExpressionAt(strings.TrimSpace(match[1]), x.token.line, x.token.column); err == nil {
					collectUsedInExpr(parsed, used)
				}
			}
		}
	case nameExpression:
		used[x.name] = true
	case unaryExpression:
		collectUsedInExpr(x.operand, used)
	case binaryExpression:
		collectUsedInExpr(x.left, used)
		collectUsedInExpr(x.right, used)
	case conditionalExpression:
		collectUsedInExpr(x.condition, used)
		collectUsedInExpr(x.consequent, used)
		collectUsedInExpr(x.alternative, used)
	case listExpression:
		for _, item := range x.items {
			collectUsedInExpr(item, used)
		}
	case tupleExpression:
		for _, item := range x.items {
			collectUsedInExpr(item, used)
		}
	case setExpression:
		for _, item := range x.items {
			collectUsedInExpr(item, used)
		}
	case dictionaryExpression:
		for i := range x.keys {
			collectUsedInExpr(x.keys[i], used)
			if i < len(x.values) {
				collectUsedInExpr(x.values[i], used)
			}
		}
	case comprehensionExpression:
		collectUsedInExpr(x.iterable, used)
		collectUsedInExpr(x.filter, used)
		collectUsedInExpr(x.element, used)
	case callExpression:
		collectUsedInExpr(x.callee, used)
		for _, arg := range x.args {
			collectUsedInExpr(arg.value, used)
		}
	case memberExpression:
		collectUsedInExpr(x.value, used)
	case indexExpression:
		collectUsedInExpr(x.value, used)
		collectUsedInExpr(x.index, used)
		collectUsedInExpr(x.start, used)
		collectUsedInExpr(x.end, used)
		collectUsedInExpr(x.step, used)
	}
}

func cloneBoolMap(source map[string]bool) map[string]bool {
	out := make(map[string]bool, len(source))
	for key, val := range source {
		out[key] = val
	}
	return out
}

func parseDiagnosticLocation(err error) (line, col int, message string) {
	line, col = 1, 1
	message = err.Error()
	var located *Error
	if errors.As(err, &located) {
		if located.Line > 0 {
			line = located.Line
		}
		if located.Column > 0 {
			col = located.Column
		}
		message = located.Message
		return line, col, message
	}
	if match := lintLineColRE.FindStringSubmatch(message); match != nil {
		fmt.Sscan(match[1], &line)
		fmt.Sscan(match[2], &col)
		message = match[3]
	}
	return line, col, message
}

// ExtractDocumentSymbols returns top-level declarations and class members for LSP outlines.
func ExtractDocumentSymbols(source, filename string) ([]DocumentSymbol, error) {
	nodes, err := parse(source, filename)
	if err != nil {
		return nil, err
	}
	var symbols []DocumentSymbol
	for _, stmt := range nodes {
		switch stmt.kind {
		case "function":
			fn := summarizeFunction(stmt)
			detail := formatFunctionSignature(fn)
			symbols = append(symbols, DocumentSymbol{
				Name:    stmt.name,
				Kind:    "function",
				Detail:  detail,
				Line:    stmt.line,
				Column:  stmt.column,
				EndLine: maxNodeLine(stmt),
			})
		case "class":
			cls := DocumentSymbol{
				Name:    stmt.name,
				Kind:    "class",
				Detail:  classDetail(stmt),
				Line:    stmt.line,
				Column:  stmt.column,
				EndLine: maxNodeLine(stmt),
			}
			for _, member := range stmt.body {
				kind := "method"
				if member.kind == "constructor" {
					kind = "constructor"
				}
				fn := summarizeFunction(member)
				cls.Children = append(cls.Children, DocumentSymbol{
					Name:    member.name,
					Kind:    kind,
					Detail:  formatFunctionSignature(fn),
					Line:    member.line,
					Column:  member.column,
					EndLine: maxNodeLine(member),
				})
			}
			symbols = append(symbols, cls)
		case "statement":
			if stmt.simple != nil && stmt.simple.kind == "let" {
				kind := "variable"
				if stmt.simple.constant {
					kind = "constant"
				}
				detail := stmt.simple.annotation
				for _, name := range stmt.simple.names {
					symbols = append(symbols, DocumentSymbol{
						Name:    name,
						Kind:    kind,
						Detail:  detail,
						Line:    stmt.line,
						Column:  stmt.column,
						EndLine: stmt.line,
					})
				}
			}
		}
	}
	return symbols, nil
}

// FindSymbolDefinition locates a named declaration in source for go-to-definition and hover.
func FindSymbolDefinition(source, filename, name string) (line, column int, detail string, found bool) {
	symbols, err := ExtractDocumentSymbols(source, filename)
	if err != nil {
		return 0, 0, "", false
	}
	for _, sym := range symbols {
		if sym.Name == name {
			return sym.Line, sym.Column, sym.Detail, true
		}
		for _, child := range sym.Children {
			if child.Name == name {
				return child.Line, child.Column, child.Detail, true
			}
		}
	}
	return 0, 0, "", false
}

func formatFunctionSignature(fn ExplainFunction) string {
	sig := fmt.Sprintf("To %s(%s)", fn.Name, strings.Join(fn.Parameters, ", "))
	if fn.ReturnType != "" {
		sig += " out " + fn.ReturnType
	}
	if len(fn.Requires) > 0 {
		sig += "\nRequires: " + strings.Join(fn.Requires, "; ")
	}
	if len(fn.Ensures) > 0 {
		sig += "\nEnsures: " + strings.Join(fn.Ensures, "; ")
	}
	return sig
}

func classDetail(stmt node) string {
	if stmt.base != "" {
		return "class based on " + stmt.base
	}
	return "class"
}

func maxNodeLine(stmt node) int {
	end := stmt.line
	for _, child := range stmt.body {
		if l := maxNodeLine(child); l > end {
			end = l
		}
	}
	for _, child := range stmt.otherwise {
		if l := maxNodeLine(child); l > end {
			end = l
		}
	}
	for _, child := range stmt.handler {
		if l := maxNodeLine(child); l > end {
			end = l
		}
	}
	return end
}
