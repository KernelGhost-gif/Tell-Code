package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/KernelGhost-gif/Tell-Code/native/internal/tell"
)

// runXRayCommand inspects foreign imports and emits either a human summary or
// the stable v1 machine-readable document. It never runs the Tell program.
func runXRayCommand(args []string, output, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("xray", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	jsonOutput := flags.Bool("json", false, "emit the versioned JSON v1 report")
	module := flags.String("module", "", "inspect one module directly: python:<name> or js:<name>")
	strict := flags.Bool("strict-types", false, "fail when a used foreign function lacks a fully declared signature")
	flags.Usage = func() {
		fmt.Fprintln(diagnostics, "Usage: tell xray [--json] [--strict-types] <file.tell>")
		fmt.Fprintln(diagnostics, "       tell xray [--json] --module <python|js>:<module>")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}

	var document *tell.XRayDocument
	if *module != "" {
		if flags.NArg() != 0 {
			fmt.Fprintln(diagnostics, "tell xray: --module cannot be combined with a Tell file")
			return 2
		}
		library, name, ok := strings.Cut(*module, ":")
		if !ok || strings.TrimSpace(library) == "" || strings.TrimSpace(name) == "" {
			fmt.Fprintln(diagnostics, "tell xray: --module expects python:<module> or js:<module>")
			return 2
		}
		item, err := tell.InspectForeignModule(library, name, ".")
		if err != nil && item.Error == "" {
			fmt.Fprintf(diagnostics, "tell xray: %v\n", err)
			return 1
		}
		document = &tell.XRayDocument{Version: 1, Imports: []tell.XRayImport{item}}
	} else {
		if flags.NArg() != 1 {
			flags.Usage()
			return 2
		}
		filename := flags.Arg(0)
		var inspected *tell.XRayDocument
		var err error
		if filename == "-" {
			var source []byte
			source, err = io.ReadAll(os.Stdin)
			if err == nil {
				inspected, err = tell.XRaySource(string(source), "-")
			}
		} else {
			inspected, err = tell.XRayFile(filename)
		}
		if err != nil {
			fmt.Fprintf(diagnostics, "tell xray: %v\n", err)
			return 1
		}
		document = inspected
	}

	if *jsonOutput {
		encoder := json.NewEncoder(output)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(document); err != nil {
			fmt.Fprintf(diagnostics, "tell xray: cannot encode report: %v\n", err)
			return 1
		}
	} else {
		renderXRaySummary(document, output)
	}

	if *strict {
		failures := xrayStrictTypeFailures(document)
		if len(failures) != 0 {
			for _, failure := range failures {
				fmt.Fprintf(diagnostics, "tell xray: strict-types: %s\n", failure)
			}
			return 1
		}
	}
	return 0
}

func xrayStrictTypeFailures(document *tell.XRayDocument) []string {
	if document == nil {
		return []string{"no X-Ray report was produced"}
	}
	var failures []string
	for _, imported := range document.Imports {
		functions := make(map[string]tell.XRayFunction, len(imported.Exports))
		for _, function := range imported.Exports {
			functions[function.Name] = function
		}
		for _, name := range imported.UsedFunctions {
			function, ok := functions[name]
			if !ok {
				failures = append(failures, fmt.Sprintf("%s.%s: no exported signature was discovered", imported.Alias, name))
				continue
			}
			if function.Confidence != "declared" {
				failures = append(failures, fmt.Sprintf("%s.%s: signature confidence is %q", imported.Alias, name, function.Confidence))
			}
		}
		if imported.Error != "" && len(imported.UsedFunctions) != 0 && len(imported.Exports) == 0 {
			// The per-symbol errors above are the useful detail. Do not add a
			// redundant import-level error.
		}
	}
	return failures
}

func renderXRaySummary(document *tell.XRayDocument, output io.Writer) {
	if document == nil || len(document.Imports) == 0 {
		fmt.Fprintln(output, "No Python or JavaScript imports found.")
		return
	}
	for index, imported := range document.Imports {
		if index > 0 {
			fmt.Fprintln(output)
		}
		fmt.Fprintf(output, "%s → %s (%s; %s)\n", imported.Alias, imported.Module, imported.Library, imported.RuntimeStatus)
		if imported.Error != "" {
			fmt.Fprintf(output, "  unavailable: %s\n", imported.Error)
			continue
		}
		for _, function := range imported.Exports {
			parameters := make([]string, 0, len(function.Parameters))
			for _, parameter := range function.Parameters {
				value := parameter.Name + ": " + parameter.Type
				if parameter.HasDefault {
					value += " = " + parameter.Default
				} else if parameter.Optional {
					value += " (optional)"
				}
				parameters = append(parameters, value)
			}
			confidence := function.Confidence
			if confidence == "" {
				confidence = "dynamic"
			}
			fmt.Fprintf(output, "  %s(%s) -> %s [%s]\n",
				function.Name, strings.Join(parameters, ", "), function.ReturnType, confidence)
			if function.Docstring != "" {
				fmt.Fprintf(output, "    %s\n", function.Docstring)
			}
		}
		if len(imported.Exports) == 0 {
			fmt.Fprintln(output, "  (no public callable exports discovered)")
		}
	}
}
