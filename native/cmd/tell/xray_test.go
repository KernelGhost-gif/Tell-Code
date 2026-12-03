package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestXRayCommandEmitsVersionedJSON(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	directory := t.TempDir()
	module := filepath.Join(directory, "math_helpers.py")
	if err := os.WriteFile(module, []byte("def add(left: int, right: int = 1) -> int:\n    return left + right\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(directory, "program.tell")
	source := "Use the Python library called " + module + " as maths.\nSay maths.add(2).\n"
	if err := os.WriteFile(program, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	var output, diagnostics bytes.Buffer
	status := runXRayCommand([]string{"--json", program}, &output, &diagnostics)
	if status != 0 || diagnostics.Len() != 0 {
		t.Fatalf("tell xray --json status=%d diagnostics=%q", status, diagnostics.String())
	}
	var report map[string]any
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON report %q: %v", output.String(), err)
	}
	if report["v"] != float64(1) {
		t.Fatalf("expected JSON v1, got %#v", report)
	}
	imports, ok := report["imports"].([]any)
	if !ok || len(imports) != 1 {
		t.Fatalf("expected one import in report: %#v", report)
	}
	item := imports[0].(map[string]any)
	if item["alias"] != "maths" || item["module"] != module {
		t.Fatalf("import details missing from report: %#v", item)
	}
}

func TestXRayCommandStrictTypesChecksOnlyUsedFunctions(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	directory := t.TempDir()
	module := filepath.Join(directory, "helpers.py")
	if err := os.WriteFile(module, []byte("def declared(value: int) -> int:\n    return value\n\ndef dynamic(value):\n    return value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(directory, "program.tell")
	if err := os.WriteFile(program, []byte("Use the Python library called "+module+" as helper.\nSay helper.declared(2).\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var output, diagnostics bytes.Buffer
	if status := runXRayCommand([]string{"--strict-types", program}, &output, &diagnostics); status != 0 {
		t.Fatalf("strict-types should pass for a fully declared used signature: %s", diagnostics.String())
	}
	if err := os.WriteFile(program, []byte("Use the Python library called "+module+" as helper.\nSay helper.dynamic(2).\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	diagnostics.Reset()
	if status := runXRayCommand([]string{"--strict-types", "--json", program}, &output, &diagnostics); status == 0 {
		t.Fatal("strict-types should reject an unannotated used signature")
	}
	if !strings.Contains(diagnostics.String(), "helper.dynamic") || !strings.Contains(diagnostics.String(), "dynamic") {
		t.Fatalf("strict-types error is not actionable: %q", diagnostics.String())
	}
}

func TestXRayCommandModuleFlagAndUsageErrors(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	var output, diagnostics bytes.Buffer
	status := runXRayCommand([]string{"--json", "--module", "python:math"}, &output, &diagnostics)
	if status != 0 {
		t.Fatalf("direct module inspection failed: %s", diagnostics.String())
	}
	var report struct {
		Version int `json:"v"`
		Imports []struct {
			Module string `json:"module"`
			RuntimeStatus string `json:"runtime_status"`
		} `json:"imports"`
	}
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Version != 1 || len(report.Imports) != 1 || report.Imports[0].Module != "math" || report.Imports[0].RuntimeStatus != "ready" {
		t.Fatalf("unexpected direct module report: %#v", report)
	}
	output.Reset()
	diagnostics.Reset()
	if status := runXRayCommand([]string{"--module", "not-a-module-specifier"}, &output, &diagnostics); status != 2 {
		t.Fatalf("malformed --module must return usage status 2, got %d", status)
	}
}
