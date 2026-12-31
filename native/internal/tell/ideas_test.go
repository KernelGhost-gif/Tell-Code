package tell

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSandboxDeniesAndAllowsCapabilities(t *testing.T) {
	dir := t.TempDir()
	allowedFile := filepath.Join(dir, "allowed.txt")
	if err := os.WriteFile(allowedFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	siblingDir := dir + "-secret"
	if err := os.MkdirAll(siblingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(siblingDir)
	secretFile := filepath.Join(siblingDir, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Deny read without allow-read.
	var out bytes.Buffer
	session := NewSession(strings.NewReader(""), &out)
	if err := session.SetSandbox(SandboxPolicy{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	err := session.Exec("Read the file "+quoteTell(allowedFile)+" into data.", "sandbox.tell")
	if err == nil || !strings.Contains(err.Error(), "sandbox denied reading file") {
		t.Fatalf("expected sandbox read denial, got %v", err)
	}

	// Prefix boundary: allowing dir must NOT allow dir-secret.
	session = NewSession(strings.NewReader(""), &out)
	if err := session.SetSandbox(SandboxPolicy{Enabled: true, AllowRead: []string{dir}}); err != nil {
		t.Fatal(err)
	}
	if err := session.Exec("Read the file "+quoteTell(allowedFile)+" into data.\nCheck that data is equal to \"hello\".", "sandbox.tell"); err != nil {
		t.Fatalf("expected allowed read to succeed, got %v", err)
	}
	if err := session.Exec("Read the file "+quoteTell(secretFile)+" into secret.", "sandbox.tell"); err == nil || !strings.Contains(err.Error(), "sandbox denied reading file") {
		t.Fatalf("expected sibling prefix read denial, got %v", err)
	}

	// Deny write without allow-write, allow when permitted.
	targetWrite := filepath.Join(dir, "out.txt")
	session = NewSession(strings.NewReader(""), &out)
	if err := session.SetSandbox(SandboxPolicy{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := session.Exec("Write \"hi\" to the file "+quoteTell(targetWrite)+".", "sandbox.tell"); err == nil || !strings.Contains(err.Error(), "sandbox denied writing file") {
		t.Fatalf("expected sandbox write denial, got %v", err)
	}
	session = NewSession(strings.NewReader(""), &out)
	if err := session.SetSandbox(SandboxPolicy{Enabled: true, AllowWrite: []string{dir}}); err != nil {
		t.Fatal(err)
	}
	if err := session.Exec("Write \"hi\" to the file "+quoteTell(targetWrite)+".", "sandbox.tell"); err != nil {
		t.Fatalf("expected allowed write to succeed, got %v", err)
	}

	// Deny foreign bridges by default.
	session = NewSession(strings.NewReader(""), &out)
	if err := session.SetSandbox(SandboxPolicy{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := session.Exec("Use the Python library called math as m.", "sandbox.tell"); err == nil || !strings.Contains(err.Error(), "sandbox denied Python") {
		t.Fatalf("expected Python denial, got %v", err)
	}
	if err := session.Exec("Use the JavaScript library called node:path as p.", "sandbox.tell"); err == nil || !strings.Contains(err.Error(), "sandbox denied JavaScript") {
		t.Fatalf("expected JavaScript denial, got %v", err)
	}

	// Sandbox must not execute Python module top-level code via X-Ray pre-registration.
	marker := filepath.Join(dir, "xray-side-effect.marker")
	evilPy := filepath.Join(dir, "evil_mod.py")
	pyBody := "with open(" + quoteTell(marker) + ", 'w') as f:\n    f.write('executed')\ndef ping():\n    return 1\n"
	if err := os.WriteFile(evilPy, []byte(pyBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := session.Exec("Use the Python library called "+evilPy+" as evil.\n", filepath.Join(dir, "sandbox.tell")); err == nil || !strings.Contains(err.Error(), "sandbox denied Python") {
		t.Fatalf("expected Python denial for local module, got %v", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("sandbox bypassed: Python module side effect ran during X-Ray (stat err=%v)", statErr)
	}

	// Timeout cancels runaway loops.
	session = NewSession(strings.NewReader(""), &out)
	if err := session.SetSandbox(SandboxPolicy{Timeout: 30 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	err = session.Exec("Let i be 0.\nWhile true:\n    Set i to i plus 1.\nEnd while.", "timeout.tell")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}
}

func TestComprehensionsAndPipelines(t *testing.T) {
	source := strings.Join([]string{
		"Let nums be [1, 2, 3, 4, 5].",
		"Let doubled be [x times 2 for each x in nums].",
		"Check that doubled is equal to [2, 4, 6, 8, 10].",
		"Let big_squares be [x times x for each x in nums where x is at least 3].",
		"Check that big_squares is equal to [9, 16, 25].",
		"Take [5, 1, 3, 3, 2, 4],",
		"    keep where item is at least 2,",
		"    unique,",
		"    sort,",
		"    transform each to item times 10,",
		"    take first 3,",
		"    and save as result.",
		"Check that result is equal to [20, 30, 40].",
		"To top_total(values):",
		"    Take values, sort descending, take first 2, sum, and give it back.",
		"End function.",
		"Check that top_total([4, 9, 2, 7]) is equal to 16.",
		"Take [\"b\", \"a\", \"a\", \"c\"], unique, sort, join with \"-\", and say it.",
	}, "\n")
	var out bytes.Buffer
	if err := RunWithIO(source, "pipelines.tell", strings.NewReader(""), &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.TrimSpace(out.String()) != "a-b-c" {
		t.Fatalf("expected stdout a-b-c, got %q", out.String())
	}
	if err := Analyze(source, "pipelines.tell"); err != nil {
		t.Fatalf("Analyze failed on pipelines/comprehensions: %v", err)
	}
}

func TestFunctionContractsAndDoctests(t *testing.T) {
	source := strings.Join([]string{
		"To divide_safely(a, b):",
		"    Requires b is not equal to 0 saying \"divisor must be non-zero\".",
		"    Ensures result times b is equal to a.",
		"    Give back a divided by b.",
		"End function.",
		"# Example: valid division",
		"#   Say divide_safely(20, 4).",
		"# Expect: 5",
		"Check that divide_safely(10, 2) is equal to 5.",
	}, "\n")
	var out bytes.Buffer
	if err := RunWithIO(source, "contracts.tell", strings.NewReader(""), &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := RunWithIO(source+"\nSay divide_safely(10, 0).", "contracts.tell", strings.NewReader(""), &out); err == nil || !strings.Contains(err.Error(), "divisor must be non-zero") {
		t.Fatalf("expected precondition error, got %v", err)
	}
	badPost := strings.Join([]string{
		"To broken(x):",
		"    Ensures result is greater than x.",
		"    Give back x.",
		"End function.",
		"Say broken(5).",
	}, "\n")
	if err := RunWithIO(badPost, "post.tell", strings.NewReader(""), &out); err == nil || !strings.Contains(err.Error(), "postcondition failed") {
		t.Fatalf("expected postcondition error, got %v", err)
	}
	results := RunDoctests(source, "contracts.tell", DefaultExecutionLimits())
	if len(results) != 1 || !results[0].Passed {
		t.Fatalf("expected 1 passing doctest, got %+v", results)
	}
}

func TestExplainWithTraceAndLintSymbols(t *testing.T) {
	source := strings.Join([]string{
		"Let constant base be 10.",
		"To add_base(x):",
		"    Requires x is at least 0.",
		"    Let unused be 99.",
		"    Give back x plus base.",
		"End function.",
		"Say add_base(5).",
	}, "\n")
	doc, err := ExplainSource(source, "sample.tell")
	if err != nil {
		t.Fatalf("ExplainSource failed: %v", err)
	}
	if doc.Summary.Functions != 1 || doc.Summary.Constants != 1 || doc.Summary.Contracts != 1 {
		t.Fatalf("unexpected explain summary: %+v", doc.Summary)
	}
	success := false
	traceEvent, _ := json.Marshal(TraceEvent{
		Version: 1, Type: "statement", Sequence: 1, Filename: "sample.tell", Line: 7, Column: 1,
		Statement: "Say add_base(5)", Error: "division by zero", ErrorKind: "RuntimeError",
	})
	finishEvent, _ := json.Marshal(TraceEvent{
		Version: 1, Type: "run.finished", Sequence: 2, Success: &success, Error: "division by zero",
	})
	if err := AttachTraceExplanation(doc, append(append(traceEvent, '\n'), finishEvent...)); err != nil {
		t.Fatalf("AttachTraceExplanation failed: %v", err)
	}
	rendered := RenderExplanation(doc)
	if !strings.Contains(rendered, "Error Narrative:") || !strings.Contains(rendered, "Requires") {
		t.Fatalf("expected error narrative and contract in rendered output:\n%s", rendered)
	}

	lintDoc := LintSource(source, "sample.tell")
	foundUnused := false
	for _, d := range lintDoc.Diagnostics {
		if d.Rule == "TELL003" && strings.Contains(d.Message, "unused") {
			foundUnused = true
		}
	}
	if !foundUnused {
		t.Fatalf("expected TELL003 unused variable warning, got %+v", lintDoc.Diagnostics)
	}
	line, _, detail, found := FindSymbolDefinition(source, "sample.tell", "add_base")
	if !found || line != 2 || !strings.Contains(detail, "Requires: x is at least 0") {
		t.Fatalf("unexpected definition result: found=%v line=%d detail=%q", found, line, detail)
	}
}

func quoteTell(path string) string {
	b, _ := json.Marshal(path)
	return string(b)
}
