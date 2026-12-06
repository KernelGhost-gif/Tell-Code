package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRunTraceCommandProducesOnlyJSONLOnStdout(t *testing.T) {
	directory := t.TempDir()
	filename := filepath.Join(directory, "program.tell")
	if err := os.WriteFile(filename, []byte("Let answer be 6 times 7.\nSay answer.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var output, diagnostics bytes.Buffer
	status := runTraceCommand([]string{"--jsonl", filename}, nil, &output, &diagnostics)
	if status != 0 {
		t.Fatalf("runTraceCommand returned %d; diagnostics: %s; trace: %s", status, diagnostics.String(), output.String())
	}
	if diagnostics.Len() != 0 {
		t.Fatalf("successful trace wrote diagnostics: %s", diagnostics.String())
	}
	lines := bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n"))
	if len(lines) == 0 {
		t.Fatal("trace output is empty")
	}
	types := make([]string, 0, len(lines))
	for _, line := range lines {
		var event struct {
			Version int    `json:"v"`
			Type    string `json:"type"`
		}
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatalf("stdout contains non-JSONL output %q: %v", line, err)
		}
		if event.Version != 1 {
			t.Fatalf("unexpected trace version: %#v", event)
		}
		types = append(types, event.Type)
	}
	foundStdout := false
	for _, eventType := range types {
		if eventType == "stdout" {
			foundStdout = true
		}
	}
	if !foundStdout || types[0] != "run.started" || types[len(types)-1] != "run.finished" {
		t.Fatalf("unexpected event sequence: %#v", types)
	}
}

func TestRunTraceCommandRequiresJSONLAndOneFile(t *testing.T) {
	var output, diagnostics bytes.Buffer
	if status := runTraceCommand(nil, nil, &output, &diagnostics); status != 64 {
		t.Fatalf("expected usage exit 64, got %d", status)
	}
	if output.Len() != 0 || diagnostics.Len() == 0 {
		t.Fatalf("usage error must be stderr-only: stdout=%q stderr=%q", output.String(), diagnostics.String())
	}
}
