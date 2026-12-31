package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode"

	"github.com/KernelGhost-gif/Tell-Code/native/internal/tell"
)

const maxLSPMessageSize = 32 * 1024 * 1024

func lspXRayEnabled() bool {
	return os.Getenv("TELL_LSP_ALLOW_XRAY") == "1"
}

type lspMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type lspServer struct {
	reader       *bufio.Reader
	writer       io.Writer
	documents    map[string]string
	shutdownSeen bool
}

func runLSPCommand(args []string, input io.Reader, output, diagnostics io.Writer) int {
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			fmt.Fprintln(diagnostics, "Usage: tell lsp")
			fmt.Fprintln(diagnostics, "Starts the Tell Language Server over stdio (JSON-RPC 2.0).")
			return 0
		}
		fmt.Fprintf(diagnostics, "tell lsp: unknown option %q\n", arg)
		return 64
	}
	server := &lspServer{
		reader:    bufio.NewReader(input),
		writer:    output,
		documents: make(map[string]string),
	}
	if err := server.serve(); err != nil {
		fmt.Fprintf(diagnostics, "tell lsp: %v\n", err)
		return 70
	}
	if server.shutdownSeen {
		return 0
	}
	return 0
}

func (s *lspServer) serve() error {
	for {
		body, err := readLSPMessage(s.reader)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		var msg lspMessage
		if err := json.Unmarshal(body, &msg); err != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			s.reply(msg.ID, map[string]any{
				"capabilities": map[string]any{
					"textDocumentSync":           1,
					"hoverProvider":              true,
					"documentFormattingProvider": true,
					"documentSymbolProvider":     true,
					"definitionProvider":         true,
					"completionProvider": map[string]any{
						"triggerCharacters": []string{".", " "},
					},
				},
				"serverInfo": map[string]any{
					"name":    "tell-lsp",
					"version": version,
				},
			})
		case "initialized":
		case "shutdown":
			s.shutdownSeen = true
			s.reply(msg.ID, nil)
		case "exit":
			return nil
		case "textDocument/didOpen":
			var params struct {
				TextDocument struct {
					URI  string `json:"uri"`
					Text string `json:"text"`
				} `json:"textDocument"`
			}
			if json.Unmarshal(msg.Params, &params) == nil {
				s.documents[params.TextDocument.URI] = params.TextDocument.Text
				s.publishDiagnostics(params.TextDocument.URI, params.TextDocument.Text)
			}
		case "textDocument/didChange":
			var params struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
				ContentChanges []struct {
					Text string `json:"text"`
				} `json:"contentChanges"`
			}
			if json.Unmarshal(msg.Params, &params) == nil && len(params.ContentChanges) > 0 {
				text := params.ContentChanges[len(params.ContentChanges)-1].Text
				s.documents[params.TextDocument.URI] = text
				s.publishDiagnostics(params.TextDocument.URI, text)
			}
		case "textDocument/didSave":
			var params struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
				Text *string `json:"text"`
			}
			if json.Unmarshal(msg.Params, &params) == nil {
				text := s.documents[params.TextDocument.URI]
				if params.Text != nil {
					text = *params.Text
					s.documents[params.TextDocument.URI] = text
				}
				s.publishDiagnostics(params.TextDocument.URI, text)
			}
		case "textDocument/didClose":
			var params struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			if json.Unmarshal(msg.Params, &params) == nil {
				delete(s.documents, params.TextDocument.URI)
				s.notify("textDocument/publishDiagnostics", map[string]any{
					"uri":         params.TextDocument.URI,
					"diagnostics": []any{},
				})
			}
		case "textDocument/completion":
			s.handleCompletion(msg)
		case "textDocument/hover":
			s.handleHover(msg)
		case "textDocument/documentSymbol":
			s.handleDocumentSymbols(msg)
		case "textDocument/definition":
			s.handleDefinition(msg)
		case "textDocument/formatting":
			s.handleFormatting(msg)
		default:
			if len(msg.ID) > 0 {
				s.reply(msg.ID, nil)
			}
		}
	}
}

func (s *lspServer) publishDiagnostics(uri, text string) {
	filename := lspURIToPath(uri)
	report := tell.LintSource(text, filename)
	items := make([]map[string]any, 0, len(report.Diagnostics))
	for _, d := range report.Diagnostics {
		severity := 3 // Information
		switch d.Severity {
		case "error":
			severity = 1
		case "warning":
			severity = 2
		}
		line := d.Line - 1
		if line < 0 {
			line = 0
		}
		col := d.Column - 1
		if col < 0 {
			col = 0
		}
		items = append(items, map[string]any{
			"range": map[string]any{
				"start": map[string]int{"line": line, "character": col},
				"end":   map[string]int{"line": line, "character": col + 1},
			},
			"severity": severity,
			"code":     d.Rule,
			"source":   "tell",
			"message":  d.Message,
		})
	}
	s.notify("textDocument/publishDiagnostics", map[string]any{
		"uri":         uri,
		"diagnostics": items,
	})
}

var lspTellKeywords = []struct {
	label  string
	detail string
}{
	{"Let", "Declare a variable: Let name be value."},
	{"Let constant", "Declare an immutable binding"},
	{"Set", "Assign a variable: Set name to value."},
	{"Say", "Print output: Say value."},
	{"If", "Conditional branch: If condition:"},
	{"Otherwise:", "Else branch"},
	{"Otherwise if", "Else-if branch"},
	{"For each", "Iterate a collection: For each item in items:"},
	{"While", "Conditional loop: While condition:"},
	{"Repeat", "Counted loop: Repeat N times:"},
	{"To", "Define a function: To name(args):"},
	{"Give back", "Return a value from a function"},
	{"Requires", "Function precondition contract"},
	{"Ensures", "Function postcondition contract (uses `result`)"},
	{"Check that", "Runtime assertion"},
	{"Take", "Collection pipeline: Take list, keep where ..., and save as result."},
	{"Try:", "Start a guarded error-handling block"},
	{"If something goes wrong:", "Handle errors inside a Try block"},
	{"Create a class called", "Declare a class"},
	{"Remember", "Assign instance field: Remember expr as this.field."},
	{"Use the module", "Import a local .tell module"},
	{"Use the Python library called", "Import a Python module via JSON bridge"},
	{"Use the JavaScript library called", "Import a Node.js module via JSON bridge"},
}

var lspTellBuiltins = []struct {
	name string
	doc  string
}{
	{"len", "Return length of a list, tuple, set, dictionary, or text."},
	{"range", "Build a numeric range list: range(end) or range(start, end, step)."},
	{"sum", "Return the numeric sum of a list."},
	{"average", "Return the arithmetic mean of a non-empty list."},
	{"min", "Return the minimum numeric value."},
	{"max", "Return the maximum numeric value."},
	{"sorted", "Return a sorted copy of a list."},
	{"reversed", "Return a reversed copy of a list."},
	{"enumerate", "Return [index, value] pairs for a list."},
	{"map", "Apply a function to every element of a list: map(fn, items)."},
	{"filter", "Keep elements where predicate is truthy: filter(fn, items)."},
	{"reduce", "Fold a list with an accumulator: reduce(fn, items, initial)."},
	{"type_of", "Return the Tell type name of a value."},
	{"abs", "Return absolute value."},
	{"sqrt", "Return square root."},
	{"round", "Round a number to optional decimal places."},
	{"str", "Convert a value to text."},
	{"number", "Convert a value to a number."},
	{"bool", "Convert a value to a boolean."},
}

func (s *lspServer) handleCompletion(msg lspMessage) {
	var params struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
		Position struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"position"`
	}
	if json.Unmarshal(msg.Params, &params) != nil {
		s.reply(msg.ID, []any{})
		return
	}
	text := s.documents[params.TextDocument.URI]
	filename := lspURIToPath(params.TextDocument.URI)
	items := []map[string]any{}

	// Dot-completion for foreign imports via Import X-Ray (opt-in to avoid executing untrusted modules on edit).
	if lspXRayEnabled() {
		if alias := aliasBeforeDot(text, params.Position.Line, params.Position.Character); alias != "" {
			if xray, err := tell.XRaySource(text, filename); err == nil {
				for _, imp := range xray.Imports {
					if imp.Alias != alias {
						continue
					}
					for _, fn := range imp.Exports {
						items = append(items, map[string]any{
							"label":         fn.Name,
							"kind":          3,
							"detail":        formatXRaySignature(fn),
							"documentation": fn.Docstring,
						})
					}
				}
			}
			if len(items) > 0 {
				s.reply(msg.ID, items)
				return
			}
		}
	}

	for _, kw := range lspTellKeywords {
		items = append(items, map[string]any{
			"label":  kw.label,
			"kind":   14,
			"detail": kw.detail,
		})
	}
	for _, fn := range lspTellBuiltins {
		items = append(items, map[string]any{
			"label":         fn.name,
			"kind":          3,
			"detail":        "builtin function",
			"documentation": fn.doc,
		})
	}
	if symbols, err := tell.ExtractDocumentSymbols(text, filename); err == nil {
		for _, sym := range symbols {
			items = append(items, map[string]any{
				"label":  sym.Name,
				"kind":   lspSymbolCompletionKind(sym.Kind),
				"detail": sym.Detail,
			})
		}
	}
	s.reply(msg.ID, items)
}

func (s *lspServer) handleHover(msg lspMessage) {
	var params struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
		Position struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"position"`
	}
	if json.Unmarshal(msg.Params, &params) != nil {
		s.reply(msg.ID, nil)
		return
	}
	text := s.documents[params.TextDocument.URI]
	filename := lspURIToPath(params.TextDocument.URI)
	word := wordAtPosition(text, params.Position.Line, params.Position.Character)
	if word == "" {
		s.reply(msg.ID, nil)
		return
	}
	if lspXRayEnabled() && strings.Contains(word, ".") {
		alias, member, _ := strings.Cut(word, ".")
		if xray, err := tell.XRaySource(text, filename); err == nil {
			for _, imp := range xray.Imports {
				if imp.Alias != alias {
					continue
				}
				for _, fn := range imp.Exports {
					if fn.Name == member {
						content := fmt.Sprintf("```tell\n%s.%s\n```\n%s", alias, formatXRaySignature(fn), fn.Docstring)
						s.reply(msg.ID, map[string]any{"contents": map[string]string{"kind": "markdown", "value": strings.TrimSpace(content)}})
						return
					}
				}
			}
		}
	}
	if _, _, detail, found := tell.FindSymbolDefinition(text, filename, word); found {
		if detail == "" {
			detail = word
		}
		s.reply(msg.ID, map[string]any{"contents": map[string]string{"kind": "markdown", "value": "```tell\n" + detail + "\n```"}})
		return
	}
	for _, fn := range lspTellBuiltins {
		if fn.name == word {
			s.reply(msg.ID, map[string]any{"contents": map[string]string{"kind": "markdown", "value": fmt.Sprintf("**%s** (builtin)\n\n%s", fn.name, fn.doc)}})
			return
		}
	}
	s.reply(msg.ID, nil)
}

func (s *lspServer) handleDocumentSymbols(msg lspMessage) {
	var params struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	if json.Unmarshal(msg.Params, &params) != nil {
		s.reply(msg.ID, []any{})
		return
	}
	text := s.documents[params.TextDocument.URI]
	filename := lspURIToPath(params.TextDocument.URI)
	symbols, err := tell.ExtractDocumentSymbols(text, filename)
	if err != nil {
		s.reply(msg.ID, []any{})
		return
	}
	result := make([]map[string]any, 0, len(symbols))
	for _, sym := range symbols {
		result = append(result, toLSPDocumentSymbol(sym))
	}
	s.reply(msg.ID, result)
}

func toLSPDocumentSymbol(sym tell.DocumentSymbol) map[string]any {
	line := sym.Line - 1
	if line < 0 {
		line = 0
	}
	endLine := sym.EndLine - 1
	if endLine < line {
		endLine = line
	}
	col := sym.Column - 1
	if col < 0 {
		col = 0
	}
	rng := map[string]any{
		"start": map[string]int{"line": line, "character": col},
		"end":   map[string]int{"line": endLine, "character": col + len(sym.Name)},
	}
	out := map[string]any{
		"name":           sym.Name,
		"detail":         sym.Detail,
		"kind":           lspSymbolKind(sym.Kind),
		"range":          rng,
		"selectionRange": rng,
	}
	if len(sym.Children) > 0 {
		children := make([]map[string]any, 0, len(sym.Children))
		for _, child := range sym.Children {
			children = append(children, toLSPDocumentSymbol(child))
		}
		out["children"] = children
	}
	return out
}

func (s *lspServer) handleDefinition(msg lspMessage) {
	var params struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
		Position struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"position"`
	}
	if json.Unmarshal(msg.Params, &params) != nil {
		s.reply(msg.ID, nil)
		return
	}
	text := s.documents[params.TextDocument.URI]
	filename := lspURIToPath(params.TextDocument.URI)
	word := wordAtPosition(text, params.Position.Line, params.Position.Character)
	if line, col, _, found := tell.FindSymbolDefinition(text, filename, word); found {
		startLine := line - 1
		if startLine < 0 {
			startLine = 0
		}
		startCol := col - 1
		if startCol < 0 {
			startCol = 0
		}
		s.reply(msg.ID, map[string]any{
			"uri": params.TextDocument.URI,
			"range": map[string]any{
				"start": map[string]int{"line": startLine, "character": startCol},
				"end":   map[string]int{"line": startLine, "character": startCol + len(word)},
			},
		})
		return
	}
	s.reply(msg.ID, nil)
}

func (s *lspServer) handleFormatting(msg lspMessage) {
	var params struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	if json.Unmarshal(msg.Params, &params) != nil {
		s.reply(msg.ID, []any{})
		return
	}
	text := s.documents[params.TextDocument.URI]
	filename := lspURIToPath(params.TextDocument.URI)
	formatted, err := tell.Format(text, filename)
	if err != nil || formatted == text {
		s.reply(msg.ID, []any{})
		return
	}
	lines := strings.Split(text, "\n")
	lastLine := len(lines) - 1
	lastCol := len(lines[lastLine])
	s.reply(msg.ID, []map[string]any{{
		"range": map[string]any{
			"start": map[string]int{"line": 0, "character": 0},
			"end":   map[string]int{"line": lastLine, "character": lastCol},
		},
		"newText": formatted,
	}})
}

func (s *lspServer) reply(id json.RawMessage, result any) {
	if len(id) == 0 {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
	if err == nil {
		_ = writeLSPMessage(s.writer, payload)
	}
}

func (s *lspServer) notify(method string, params any) {
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
	if err == nil {
		_ = writeLSPMessage(s.writer, payload)
	}
}

func readLSPMessage(reader *bufio.Reader) ([]byte, error) {
	contentLength := -1
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("malformed LSP header line %q", line)
		}
		if strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			if contentLength >= 0 {
				return nil, fmt.Errorf("duplicate Content-Length header")
			}
			value = strings.TrimSpace(value)
			parsed, convErr := strconv.Atoi(value)
			if convErr != nil || parsed < 0 || parsed > maxLSPMessageSize {
				return nil, fmt.Errorf("invalid Content-Length %q", value)
			}
			contentLength = parsed
		}
	}
	if contentLength < 0 {
		return nil, fmt.Errorf("missing Content-Length header")
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(reader, body); err != nil {
		return nil, err
	}
	return body, nil
}

func writeLSPMessage(writer io.Writer, body []byte) error {
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(body))
	if _, err := io.WriteString(writer, header); err != nil {
		return err
	}
	_, err := writer.Write(body)
	return err
}

func lspURIToPath(uri string) string {
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Scheme != "file" {
		return uri
	}
	decoded, err := url.PathUnescape(parsed.Path)
	if err != nil {
		decoded = parsed.Path
	}
	if len(decoded) > 2 && decoded[0] == '/' &&
		((decoded[1] >= 'a' && decoded[1] <= 'z') || (decoded[1] >= 'A' && decoded[1] <= 'Z')) &&
		decoded[2] == ':' {
		decoded = decoded[1:]
	}
	return decoded
}

func wordAtPosition(text string, line, character int) string {
	lines := strings.Split(text, "\n")
	if line < 0 || line >= len(lines) {
		return ""
	}
	runes := []rune(lines[line])
	if character < 0 || character > len(runes) {
		return ""
	}
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.' }
	start := character
	for start > 0 && isWord(runes[start-1]) {
		start--
	}
	end := character
	for end < len(runes) && isWord(runes[end]) {
		end++
	}
	return strings.Trim(string(runes[start:end]), ".")
}

func aliasBeforeDot(text string, line, character int) string {
	lines := strings.Split(text, "\n")
	if line < 0 || line >= len(lines) {
		return ""
	}
	runes := []rune(lines[line])
	if character <= 0 || character > len(runes) {
		return ""
	}
	idx := character - 1
	for idx >= 0 && runes[idx] != '.' && (unicode.IsLetter(runes[idx]) || unicode.IsDigit(runes[idx]) || runes[idx] == '_') {
		idx--
	}
	if idx <= 0 || runes[idx] != '.' {
		return ""
	}
	end := idx
	start := idx - 1
	for start >= 0 && (unicode.IsLetter(runes[start]) || unicode.IsDigit(runes[start]) || runes[start] == '_') {
		start--
	}
	return string(runes[start+1 : end])
}

func formatXRaySignature(fn tell.XRayFunction) string {
	params := make([]string, len(fn.Parameters))
	for i, p := range fn.Parameters {
		params[i] = fmt.Sprintf("%s: %s", p.Name, p.Type)
	}
	return fmt.Sprintf("%s(%s) -> %s [%s]", fn.Name, strings.Join(params, ", "), fn.ReturnType, fn.Confidence)
}

func lspSymbolKind(kind string) int {
	switch kind {
	case "class":
		return 5
	case "method":
		return 6
	case "constructor":
		return 9
	case "function":
		return 12
	case "constant":
		return 14
	default:
		return 13
	}
}

func lspSymbolCompletionKind(kind string) int {
	switch kind {
	case "class":
		return 7
	case "function", "method", "constructor":
		return 3
	case "constant":
		return 21
	default:
		return 6
	}
}
