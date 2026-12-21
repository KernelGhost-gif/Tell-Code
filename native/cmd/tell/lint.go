package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/KernelGhost-gif/Tell-Code/native/internal/tell"
)

func runLintCommand(args []string, output, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("lint", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	jsonOutput := flags.Bool("json", false, "emit versioned JSON v1 lint reports")
	strict := flags.Bool("strict", false, "fail on warnings as well as errors")
	flags.Usage = func() {
		fmt.Fprintln(diagnostics, "Usage: tell lint [--json] [--strict] <file.tell|directory|->")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 64
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 64
	}
	target := flags.Arg(0)
	var docs []*tell.LintDocument
	if target == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintf(diagnostics, "tell lint: cannot read stdin: %v\n", err)
			return 74
		}
		docs = append(docs, tell.LintSource(string(data), "<stdin>"))
	} else {
		files, err := discoverTellFiles(target)
		if err != nil {
			fmt.Fprintf(diagnostics, "tell lint: %v\n", err)
			return 74
		}
		for _, file := range files {
			doc, lintErr := tell.LintFile(file)
			if lintErr != nil {
				fmt.Fprintf(diagnostics, "tell lint: %v\n", lintErr)
				return 74
			}
			docs = append(docs, doc)
		}
	}

	totalErrors, totalWarnings := 0, 0
	for _, doc := range docs {
		totalErrors += doc.ErrorCount
		totalWarnings += doc.WarningCount
	}

	if *jsonOutput {
		encoder := json.NewEncoder(output)
		encoder.SetIndent("", "  ")
		var payload any
		if len(docs) == 1 {
			payload = docs[0]
		} else {
			payload = struct {
				Version int                  `json:"v"`
				Reports []*tell.LintDocument `json:"reports"`
				Errors  int                  `json:"error_count"`
				Warns   int                  `json:"warning_count"`
			}{Version: 1, Reports: docs, Errors: totalErrors, Warns: totalWarnings}
		}
		if err := encoder.Encode(payload); err != nil {
			fmt.Fprintf(diagnostics, "tell lint: cannot encode JSON: %v\n", err)
			return 70
		}
	} else {
		for _, doc := range docs {
			for _, item := range doc.Diagnostics {
				fmt.Fprintf(output, "%s:%d:%d: [%s] %s: %s\n", item.Filename, item.Line, item.Column, item.Severity, item.Rule, item.Message)
				if item.Suggestion != "" {
					fmt.Fprintf(output, "  hint: %s\n", item.Suggestion)
				}
			}
		}
		fmt.Fprintf(output, "Linted %d file(s): %d error(s), %d warning(s).\n", len(docs), totalErrors, totalWarnings)
	}
	if totalErrors > 0 || (*strict && totalWarnings > 0) {
		return 1
	}
	return 0
}

func discoverTellFiles(target string) ([]string, error) {
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{target}, nil
	}
	var files []string
	excluded := map[string]bool{".git": true, ".venv": true, "__pycache__": true, "node_modules": true, "vendor": true, "build": true, "dist": true}
	err = filepath.WalkDir(target, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && path != target {
			name := entry.Name()
			if strings.HasPrefix(name, ".") || excluded[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".tell") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}
