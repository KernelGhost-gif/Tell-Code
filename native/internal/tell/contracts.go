package tell

import (
	"bytes"
	"fmt"
	"os"
	"strings"
)

// contractSpec represents a Requires precondition or Ensures postcondition
// attached to a Tell function, method, or constructor.
type contractSpec struct {
	condition     string
	conditionExpr expression
	messageExpr   expression
	line          int
	column        int
}

func parseContractStatement(source string, line, column int) (*simpleStatement, bool) {
	kind := ""
	rest := ""
	if tail, ok := prefixFold(source, "requires "); ok {
		kind = "requires"
		rest = tail
	} else if tail, ok := prefixFold(source, "ensures "); ok {
		kind = "ensures"
		rest = tail
	} else {
		return nil, false
	}
	condText := strings.TrimSpace(rest)
	msgText := ""
	hasMsg := false
	if left, right, ok := splitFoldOnce(rest, " saying "); ok {
		condText = strings.TrimSpace(left)
		msgText = strings.TrimSpace(right)
		hasMsg = true
	}
	if condText == "" || (hasMsg && msgText == "") {
		return nil, false
	}
	condOffset := strings.Index(strings.ToLower(source), strings.ToLower(condText))
	if condOffset < 0 {
		condOffset = len(kind) + 1
	}
	condExpr, err := parseTellExpressionAt(condText, line, column+condOffset)
	if err != nil {
		return nil, false
	}
	var msgExpr expression
	if hasMsg {
		msgOffset := strings.LastIndex(source, msgText)
		if msgOffset < 0 {
			msgOffset = 0
		}
		parsedMsg, msgErr := parseTellExpressionAt(msgText, line, column+msgOffset)
		if msgErr != nil {
			return nil, false
		}
		msgExpr = parsedMsg
	}
	return &simpleStatement{
		kind:          kind,
		source:        condText,
		expression:    condExpr,
		target:        msgExpr,
		hasExpression: true,
		hasTarget:     hasMsg,
	}, true
}

func extractFunctionContracts(body []node) (requires, ensures []contractSpec, remaining []node) {
	remaining = make([]node, 0, len(body))
	for _, stmt := range body {
		if stmt.kind == "statement" && stmt.simple != nil {
			if stmt.simple.kind == "requires" {
				requires = append(requires, contractSpec{
					condition:     stmt.simple.source,
					conditionExpr: stmt.simple.expression,
					messageExpr:   stmt.simple.target,
					line:          stmt.line,
					column:        stmt.column,
				})
				continue
			}
			if stmt.simple.kind == "ensures" {
				ensures = append(ensures, contractSpec{
					condition:     stmt.simple.source,
					conditionExpr: stmt.simple.expression,
					messageExpr:   stmt.simple.target,
					line:          stmt.line,
					column:        stmt.column,
				})
				continue
			}
		}
		remaining = append(remaining, stmt)
	}
	return requires, ensures, remaining
}

func (r *runtime) checkContracts(fnName, kindLabel string, specs []contractSpec, e *env) error {
	for _, spec := range specs {
		value, err := r.evalExpression(spec.conditionExpr, e)
		if err != nil {
			return err
		}
		if truthy(value) {
			continue
		}
		message := fmt.Sprintf("%s failed in %s: %s", kindLabel, fnName, spec.condition)
		if spec.messageExpr != nil {
			msgValue, msgErr := r.evalExpression(spec.messageExpr, e)
			if msgErr == nil {
				message = fmt.Sprintf("%s failed in %s: %s", kindLabel, fnName, display(msgValue))
			}
		}
		return &Error{
			Kind:     "ContractError",
			Message:  message,
			Filename: r.filename,
			Line:     spec.line,
			Column:   spec.column,
		}
	}
	return nil
}

// Doctest represents a runnable "# Example:" comment block paired with "# Expect:".
type Doctest struct {
	Name     string
	Filename string
	Line     int
	Code     string
	Expected string
}

// DoctestResult captures the outcome of running one Doctest.
type DoctestResult struct {
	Test   Doctest
	Passed bool
	Actual string
	Error  string
}

// DiscoverDoctests extracts runnable "# Example:" / "# Expect:" blocks from Tell source.
func DiscoverDoctests(source, filename string) []Doctest {
	lines := strings.Split(source, "\n")
	var tests []Doctest
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		body := strings.TrimSpace(strings.TrimPrefix(trimmed, "#"))
		name, ok := prefixFold(body, "example:")
		if !ok {
			continue
		}
		startLine := i + 1
		var codeLines []string
		var expectLines []string
		sawExpect := false
		j := i + 1
		for ; j < len(lines); j++ {
			nextTrimmed := strings.TrimSpace(lines[j])
			if !strings.HasPrefix(nextTrimmed, "#") {
				break
			}
			rawComment := strings.TrimPrefix(nextTrimmed, "#")
			commentTrim := strings.TrimSpace(rawComment)
			if expected, isExpect := prefixFold(commentTrim, "expect:"); isExpect {
				sawExpect = true
				expectLines = append(expectLines, expected)
				continue
			}
			if sawExpect {
				// Stop once a new non-Expect comment block starts after Expect lines.
				if _, isNextExample := prefixFold(commentTrim, "example:"); isNextExample {
					break
				}
				if commentTrim == "" {
					break
				}
				break
			}
			codeLines = append(codeLines, rawComment)
		}
		if sawExpect && len(codeLines) > 0 {
			tests = append(tests, Doctest{
				Name:     strings.TrimSpace(name),
				Filename: filename,
				Line:     startLine,
				Code:     dedentCommentLines(codeLines),
				Expected: strings.Join(expectLines, "\n"),
			})
		}
		i = j - 1
	}
	return tests
}

func dedentCommentLines(lines []string) string {
	minIndent := -1
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if minIndent < 0 || indent < minIndent {
			minIndent = indent
		}
	}
	out := make([]string, len(lines))
	for idx, line := range lines {
		if minIndent > 0 && len(line) >= minIndent && strings.TrimSpace(line) != "" {
			out[idx] = line[minIndent:]
		} else {
			out[idx] = strings.TrimLeft(line, " \t")
		}
	}
	return strings.Join(out, "\n")
}

// RunDoctests executes every discovered doctest against a fresh session that first
// loads declarations from source (suppressing top-level stdout from the host file).
func RunDoctests(source, filename string, limits ExecutionLimits) []DoctestResult {
	tests := DiscoverDoctests(source, filename)
	results := make([]DoctestResult, 0, len(tests))
	for _, dt := range tests {
		var hostDiscard bytes.Buffer
		session := NewSessionWithLimits(strings.NewReader(""), &hostDiscard, limits)
		if err := session.Exec(source, filename); err != nil {
			results = append(results, DoctestResult{
				Test:   dt,
				Passed: false,
				Error:  fmt.Sprintf("failed to load %s: %v", filename, err),
			})
			continue
		}
		var output bytes.Buffer
		session.runtime.output = &output
		if err := session.Exec(dt.Code, fmt.Sprintf("%s#example-line-%d", filename, dt.Line)); err != nil {
			results = append(results, DoctestResult{
				Test:   dt,
				Passed: false,
				Actual: normalizeDoctestOutput(output.String()),
				Error:  err.Error(),
			})
			continue
		}
		actual := normalizeDoctestOutput(output.String())
		expected := normalizeDoctestOutput(dt.Expected)
		results = append(results, DoctestResult{
			Test:   dt,
			Passed: actual == expected,
			Actual: actual,
		})
	}
	return results
}

// RunDoctestFile reads filename and executes any embedded "# Example:" doctests.
func RunDoctestFile(filename string, limits ExecutionLimits) ([]DoctestResult, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	return RunDoctests(string(data), filename, limits), nil
}

func normalizeDoctestOutput(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.TrimRight(text, "\n")
}
