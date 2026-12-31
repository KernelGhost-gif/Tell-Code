package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KernelGhost-gif/Tell-Code/native/internal/tell"
)

func TestExplainAndLintCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "demo.tell")
	source := strings.Join([]string{
		"To greet(name):",
		"    Give back \"Hello, \" plus name.",
		"End function.",
		"# Example: basic greeting",
		"#   Say greet(\"Ada\").",
		"# Expect: Hello, Ada",
		"Check that greet(\"Tell\") is equal to \"Hello, Tell\".",
	}, "\n")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	if status := runExplainCommand([]string{"--json", path}, &out, &diag); status != 0 {
		t.Fatalf("tell explain failed: status=%d diag=%q", status, diag.String())
	}
	var explained tell.ExplainDocument
	if err := json.Unmarshal(out.Bytes(), &explained); err != nil || explained.Summary.Functions != 1 || explained.Doctests != 1 {
		t.Fatalf("unexpected explain JSON: err=%v doc=%+v raw=%s", err, explained, out.String())
	}

	out.Reset()
	diag.Reset()
	if status := runLintCommand([]string{"--json", path}, &out, &diag); status != 0 {
		t.Fatalf("tell lint failed: status=%d out=%q diag=%q", status, out.String(), diag.String())
	}

	out.Reset()
	diag.Reset()
	if status := runDoctestsCommand(path, tell.DefaultExecutionLimits(), &out, &diag); status != 0 || !strings.Contains(out.String(), "1 passed, 0 failed") {
		t.Fatalf("doctests failed: status=%d out=%q diag=%q", status, out.String(), diag.String())
	}
}

func TestLSPServerLifecycle(t *testing.T) {
	frame := func(payload string) string {
		return fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(payload), payload)
	}
	docText := "To double(n):\n    Requires n is at least 0.\n    Give back n times 2.\nEnd function.\nSay double(4)."
	docJSON, _ := json.Marshal(docText)
	var input bytes.Buffer
	input.WriteString(frame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	input.WriteString(frame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///demo.tell","text":%s}}}`, docJSON)))
	input.WriteString(frame(`{"jsonrpc":"2.0","id":2,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///demo.tell","position":{"line":4,"character":6}}}}`))
	input.WriteString(frame(`{"jsonrpc":"2.0","id":3,"method":"textDocument/documentSymbol","params":{"textDocument":{"uri":"file:///demo.tell"}}}`))
	input.WriteString(frame(`{"jsonrpc":"2.0","id":4,"method":"shutdown"}`))
	input.WriteString(frame(`{"jsonrpc":"2.0","method":"exit"}`))

	var output, diag bytes.Buffer
	if status := runLSPCommand(nil, &input, &output, &diag); status != 0 {
		t.Fatalf("tell lsp exited %d: %s", status, diag.String())
	}
	rendered := output.String()
	if !strings.Contains(rendered, `"tell-lsp"`) || !strings.Contains(rendered, "publishDiagnostics") || !strings.Contains(rendered, "Requires: n is at least 0") {
		t.Fatalf("unexpected LSP output:\n%s", rendered)
	}
}

func TestLSPFramingAndURIHardening(t *testing.T) {
	if _, err := readLSPMessage(bufio.NewReader(strings.NewReader("Content-Length: 9999999999\r\n\r\n"))); err == nil {
		t.Fatal("expected oversized Content-Length to be rejected")
	}
	if _, err := readLSPMessage(bufio.NewReader(strings.NewReader("Content-Length: 2\r\nContent-Length: 2\r\n\r\n{}"))); err == nil {
		t.Fatal("expected duplicate Content-Length to be rejected")
	}
	if _, err := readLSPMessage(bufio.NewReader(strings.NewReader("NotAHeader\r\n\r\n"))); err == nil {
		t.Fatal("expected malformed header to be rejected")
	}
	if got := lspURIToPath("file:///C:/my%20project/demo.tell"); got != "C:/my project/demo.tell" {
		t.Fatalf("unexpected decoded Windows URI path: %q", got)
	}
	if got := lspURIToPath("file:///tmp/my%20dir/demo.tell"); got != "/tmp/my dir/demo.tell" {
		t.Fatalf("unexpected decoded POSIX URI path: %q", got)
	}
}
