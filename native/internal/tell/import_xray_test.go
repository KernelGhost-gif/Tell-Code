package tell

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeXRayFixture(t *testing.T, directory, name, source string) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func findXRayFunction(t *testing.T, imported XRayImport, name string) XRayFunction {
	t.Helper()
	for _, function := range imported.Exports {
		if function.Name == name {
			return function
		}
	}
	t.Fatalf("function %q not discovered in exports: %#v", name, imported.Exports)
	return XRayFunction{}
}

func TestXRayPythonAnnotationsAndDoesNotInvokeExports(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	directory := t.TempDir()
	marker := filepath.Join(directory, "function-was-called.marker")
	pythonSource := strings.Join([]string{
		"def summarize(values: list[int], scale: float = 1.5, label: str = 'x') -> dict[str, int]:",
		"    \"\"\"Summarize values without running during inspection.\"\"\"",
		"    with open('function-was-called.marker', 'w') as output:",
		"        output.write('called')",
		"    return {'count': len(values)}",
		"",
		"def dynamic(value):",
		"    return value",
		"",
		"def nothing() -> None:",
		"    return None",
	}, "\n")
	module := writeXRayFixture(t, directory, "fixture.py", pythonSource)
	source := "Use the Python library called " + module + " as metrics.\nSay metrics.summarize([1, 2]).\n"
	report, err := XRaySource(source, filepath.Join(directory, "program.tell"))
	if err != nil {
		t.Fatal(err)
	}
	if report.Version != 1 || len(report.Imports) != 1 {
		t.Fatalf("unexpected X-Ray envelope: %#v", report)
	}
	imported := report.Imports[0]
	if imported.Alias != "metrics" || imported.Library != "python" || imported.RuntimeStatus != "ready" {
		t.Fatalf("unexpected import metadata: %#v", imported)
	}
	summary := findXRayFunction(t, imported, "summarize")
	if summary.Confidence != "declared" || summary.ReturnType != "dictionary" {
		t.Fatalf("unexpected declared signature: %#v", summary)
	}
	expected := []struct{ name, typ, defaultValue string }{
		{"values", "list of number", ""},
		{"scale", "number", "1.5"},
		{"label", "text", "\"x\""},
	}
	for index, item := range expected {
		if index >= len(summary.Parameters) {
			t.Fatalf("missing parameter %q: %#v", item.name, summary.Parameters)
		}
		got := summary.Parameters[index]
		if got.Name != item.name || got.Type != item.typ || got.Confidence != "declared" {
			t.Fatalf("parameter %d mismatch: got %#v want %q:%q", index, got, item.name, item.typ)
		}
		if item.defaultValue != "" && (!got.HasDefault || got.Default != item.defaultValue) {
			t.Fatalf("parameter %q default = %#v, want %q", got.Name, got, item.defaultValue)
		}
	}
	if summary.Docstring == "" {
		t.Fatal("Python docstring was not captured")
	}
	dynamic := findXRayFunction(t, imported, "dynamic")
	if dynamic.Confidence != "dynamic" || dynamic.Parameters[0].Type != "any" || dynamic.Parameters[0].Confidence != "dynamic" {
		t.Fatalf("unannotated Python signature should be dynamic: %#v", dynamic)
	}
	if nothing := findXRayFunction(t, imported, "nothing"); nothing.ReturnType != "nothing" || nothing.ReturnConfidence != "declared" {
		t.Fatalf("None return annotation was not mapped: %#v", nothing)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("foreign function was invoked during inspection (marker stat error: %v)", err)
	}
	if len(imported.UsedFunctions) != 1 || imported.UsedFunctions[0] != "summarize" {
		t.Fatalf("used function scan mismatch: %#v", imported.UsedFunctions)
	}
}

func TestXRayJavaScriptDeclarationAndJSDocMetadata(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	directory := t.TempDir()
	marker := filepath.Join(directory, "function-was-called.marker")
	jsSource := strings.Join([]string{
		"const fs = require('node:fs');",
		"exports.average = function(values) { return values.reduce((a, b) => a + b, 0) / values.length; };",
		"exports.dangerous = function() { fs.writeFileSync('function-was-called.marker', 'called'); };",
		"/** Scale an input value.",
		" * @param {number} value The input value.",
		" * @param {number} factor The multiplier.",
		" * @returns {number} The scaled value.",
		" */",
		"const scaled = (value, factor = 2) => value * factor;",
		"exports.scaled = scaled;",
	}, "\n")
	writeXRayFixture(t, directory, "fixture.cjs", jsSource)
	declarations := strings.Join([]string{
		"/** Average a list of measurements.",
		" * @param {number[]} values The measured values.",
		" * @returns {number} The arithmetic mean.",
		" */",
		"export declare function average(values: number[]): number;",
		"export declare const labelFor: (flag: boolean, title?: string) => string;",
	}, "\n")
	writeXRayFixture(t, directory, "fixture.d.ts", declarations)
	source := "Use the JavaScript library called ./fixture.cjs as metrics.\nSay metrics.average([1, 2]).\n"
	report, err := XRaySource(source, filepath.Join(directory, "program.tell"))
	if err != nil {
		t.Fatal(err)
	}
	if report.Version != 1 || len(report.Imports) != 1 {
		t.Fatalf("unexpected JavaScript X-Ray envelope: %#v", report)
	}
	imported := report.Imports[0]
	if imported.RuntimeStatus != "ready" || imported.Library != "javascript" {
		t.Fatalf("JavaScript module not ready: %#v", imported)
	}
	average := findXRayFunction(t, imported, "average")
	if average.Confidence != "declared" || average.ReturnType != "number" || average.ReturnConfidence != "declared" {
		t.Fatalf("declaration signature not applied: %#v", average)
	}
	if len(average.Parameters) != 1 || average.Parameters[0].Type != "list of number" || average.Parameters[0].Confidence != "declared" {
		t.Fatalf("declaration parameters not mapped: %#v", average.Parameters)
	}
	if !strings.Contains(average.Docstring, "Average a list") {
		t.Fatalf("JSDoc description missing: %q", average.Docstring)
	}
	label := findXRayFunction(t, imported, "labelFor")
	if label.ReturnType != "text" || label.Confidence != "declared" || len(label.Parameters) != 2 {
		t.Fatalf("TypeScript exported const signature not discovered: %#v", label)
	}
	if label.Parameters[0].Type != "boolean" || label.Parameters[1].Type != "text" || !label.Parameters[1].Optional {
		t.Fatalf("TypeScript parameter metadata is incorrect: %#v", label.Parameters)
	}
	scaled := findXRayFunction(t, imported, "scaled")
	if scaled.Confidence != "declared" || scaled.ReturnType != "number" || len(scaled.Parameters) != 2 {
		t.Fatalf("JSDoc on exported arrow function was not applied: %#v", scaled)
	}
	if scaled.Parameters[0].Type != "number" || scaled.Parameters[1].Type != "number" ||
		!scaled.Parameters[1].HasDefault || scaled.Parameters[1].Default != "2" {
		t.Fatalf("JSDoc/default metadata was not merged with the runtime signature: %#v", scaled.Parameters)
	}
	if len(imported.UsedFunctions) != 1 || imported.UsedFunctions[0] != "average" {
		t.Fatalf("JavaScript used function scan mismatch: %#v", imported.UsedFunctions)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("foreign JavaScript function was invoked during inspection (marker stat error: %v)", err)
	}
}

func TestXRayMissingModuleAndV1JSON(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	report, err := XRaySource("Use the Python library called tell_xray_module_that_does_not_exist as missing.\n", filepath.Join(t.TempDir(), "program.tell"))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Imports) != 1 || report.Imports[0].RuntimeStatus != "unavailable" || report.Imports[0].Error == "" {
		t.Fatalf("missing module should remain visible in the report: %#v", report)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(encoded, &schema); err != nil {
		t.Fatal(err)
	}
	if schema["v"] != float64(1) {
		t.Fatalf("expected v1 JSON schema, got %s", encoded)
	}
	if _, ok := schema["imports"].([]any); !ok {
		t.Fatalf("v1 JSON schema must contain imports: %s", encoded)
	}
}

func TestXRayJavaScriptTypeMapping(t *testing.T) {
	cases := map[string]string{
		"number": "number", "string": "text", "boolean": "boolean",
		"void": "nothing", "Record<string, number>": "dictionary",
		"number[]": "list of number", "Array<string>": "list of text",
		"Promise<number>": "number", "unknown": "any",
	}
	for source, expected := range cases {
		if got := mapJavaScriptType(source); got != expected {
			t.Errorf("mapJavaScriptType(%q) = %q, want %q", source, got, expected)
		}
	}
}


func TestLocalPythonImportDerivesAliasFromFilename(t *testing.T) {
	directory := t.TempDir()
	module := filepath.Join(directory, "helpers.py")
	source := "Use the Python library called " + module + ".\n"
	nodes, err := parse(source, filepath.Join(directory, "program.tell"))
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].simple == nil || nodes[0].simple.kind != "import_python" {
		t.Fatalf("local Python import was not parsed: %#v", nodes)
	}
	if got := nodes[0].simple.names[0]; got != "helpers" {
		t.Fatalf("default local Python alias = %q, want helpers", got)
	}
}


func TestCallPythonSupportsLocalModulePath(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	directory := t.TempDir()
	module := writeXRayFixture(t, directory, "local_bridge.py", "def increment(value: int) -> int:\n    return value + 1\n")
	result, err := callPython(module, "increment", []any{float64(41)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if value, ok := result.(float64); !ok || value != 42 {
		t.Fatalf("local Python bridge returned %#v, want 42", result)
	}
}
