package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseRaceEngines(t *testing.T) {
	engines, err := parseRaceEngines("go-interp, tellc-orc,go-jit")
	if err != nil {
		t.Fatal(err)
	}
	if len(engines) != 3 || string(engines[0]) != "go-interp" || string(engines[1]) != "tellc-orc" {
		t.Fatalf("unexpected engine parse: %#v", engines)
	}
	if _, err := parseRaceEngines("go-interp,unknown"); err == nil {
		t.Fatal("unknown engine was accepted")
	}
	if _, err := parseRaceEngines("go-interp,go-interp"); err == nil {
		t.Fatal("duplicate engine was accepted")
	}
}

func TestRunRaceCommandRequiresExactlyOneMode(t *testing.T) {
	for _, args := range [][]string{nil, {"--conformance", "--fuzz"}} {
		var output, diagnostics bytes.Buffer
		if status := runRaceCommand(args, &output, &diagnostics); status != 64 {
			t.Fatalf("args %v: expected 64, got %d", args, status)
		}
		if diagnostics.Len() == 0 {
			t.Fatalf("args %v: expected usage diagnostics", args)
		}
	}
}

func TestRunRaceCommandRejectsUnexpectedPositionals(t *testing.T) {
	var output, diagnostics bytes.Buffer
	status := runRaceCommand([]string{"--fuzz", "extra"}, &output, &diagnostics)
	if status != 64 || !strings.Contains(diagnostics.String(), "positional") {
		t.Fatalf("unexpected status=%d diagnostics=%q", status, diagnostics.String())
	}
}
