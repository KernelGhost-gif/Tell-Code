package tell

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	foreignWorkerCallTimeout = 30 * time.Second
	foreignWorkerCloseGrace  = 750 * time.Millisecond
	foreignWorkerMaxLine     = 8 * 1024 * 1024
	foreignWorkerStderrLimit = 16 * 1024
	foreignWorkerMarker      = "\x1eTELL_JSON\x1e"
)

type foreignWorkerResponse struct {
	ID     uint64 `json:"id"`
	Result any    `json:"result"`
	Error  string `json:"error"`
}

type foreignApplicationError struct{ message string }

func (e foreignApplicationError) Error() string { return e.message }

type foreignTailBuffer struct {
	mu   sync.Mutex
	data []byte
	max  int
}

func (b *foreignTailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 {
		b.max = foreignWorkerStderrLimit
	}
	b.data = append(b.data, p...)
	if len(b.data) > b.max {
		b.data = append([]byte(nil), b.data[len(b.data)-b.max:]...)
	}
	return len(p), nil
}

func (b *foreignTailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(append([]byte(nil), b.data...)))
}

type foreignLimitedBuffer struct {
	mu        sync.Mutex
	data      []byte
	max       int
	truncated bool
}

func (b *foreignLimitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 {
		b.max = foreignWorkerMaxLine
	}
	remaining := b.max - len(b.data)
	if remaining > 0 {
		if len(p) > remaining {
			b.data = append(b.data, p[:remaining]...)
			b.truncated = true
		} else {
			b.data = append(b.data, p...)
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *foreignLimitedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.data...)
}

func (b *foreignLimitedBuffer) String() string {
	return string(b.Bytes())
}

func (b *foreignLimitedBuffer) wasTruncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}

type foreignWorker struct {
	language string
	command  *exec.Cmd
	stdin    io.WriteCloser
	stdout   *bufio.Reader
	stderr   *foreignTailBuffer
	done     chan error

	callMu  sync.Mutex
	stateMu sync.Mutex
	nextID  uint64
	closed  bool
}

func startForeignWorker(language, executable, workingDirectory string) (*foreignWorker, error) {
	var command *exec.Cmd
	switch language {
	case "python":
		command = exec.Command(executable, "-u", "-c", pythonResidentBridge)
	case "javascript":
		command = exec.Command(executable, "--input-type=module", "-e", javaScriptResidentBridge)
	default:
		return nil, fmt.Errorf("unsupported foreign runtime %q", language)
	}
	if workingDirectory != "" {
		command.Dir = workingDirectory
	}

	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("create %s worker stdin: %w", language, err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("create %s worker stdout: %w", language, err)
	}
	stderr := &foreignTailBuffer{max: foreignWorkerStderrLimit}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("start %s worker: %w", language, err)
	}

	worker := &foreignWorker{
		language: language,
		command:  command,
		stdin:    stdin,
		stdout:   bufio.NewReaderSize(stdout, 64*1024),
		stderr:   stderr,
		done:     make(chan error, 1),
	}
	go func() {
		worker.done <- command.Wait()
		close(worker.done)
	}()
	return worker, nil
}

func (w *foreignWorker) isClosed() bool {
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	return w.closed
}

func (w *foreignWorker) terminate() {
	w.stateMu.Lock()
	w.closed = true
	process := w.command.Process
	w.stateMu.Unlock()
	if process != nil {
		_ = process.Kill()
	}
}

func (w *foreignWorker) readLine(maxBytes int) ([]byte, error) {
	line := make([]byte, 0, 1024)
	for {
		part, err := w.stdout.ReadSlice('\n')
		if len(line)+len(part) > maxBytes {
			return nil, fmt.Errorf("%s worker response exceeded %d bytes", w.language, maxBytes)
		}
		line = append(line, part...)
		if err == nil {
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return line, err
	}
}

func writeWorkerLine(writer io.Writer, line []byte) error {
	for len(line) > 0 {
		written, err := writer.Write(line)
		if err != nil {
			return err
		}
		if written <= 0 {
			return io.ErrShortWrite
		}
		line = line[written:]
	}
	return nil
}

func (w *foreignWorker) call(request map[string]any) (any, error) {
	w.callMu.Lock()
	defer w.callMu.Unlock()

	if w.isClosed() {
		return nil, fmt.Errorf("%s worker is not running", w.language)
	}
	w.nextID++
	request["id"] = w.nextID
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode %s worker request: %w", w.language, err)
	}
	payload = append(payload, '\n')
	if err := writeWorkerLine(w.stdin, payload); err != nil {
		w.terminate()
		return nil, fmt.Errorf("write to %s worker: %w (stderr: %s)", w.language, err, w.stderr.String())
	}

	requestID := w.nextID
	var timedOut atomic.Bool
	timer := time.AfterFunc(foreignWorkerCallTimeout, func() {
		timedOut.Store(true)
		w.terminate()
	})
	defer timer.Stop()

	for {
		line, readErr := w.readLine(foreignWorkerMaxLine)
		if readErr != nil {
			w.terminate()
			if timedOut.Load() {
				return nil, fmt.Errorf("%s call exceeded the %s limit", w.language, foreignWorkerCallTimeout)
			}
			if readErr == io.EOF {
				select {
				case waitErr := <-w.done:
					if waitErr != nil {
						readErr = waitErr
					}
				default:
				}
			}
			return nil, fmt.Errorf("read from %s worker: %w (stderr: %s)", w.language, readErr, w.stderr.String())
		}

		marker := []byte(foreignWorkerMarker)
		index := bytes.Index(line, marker)
		if index < 0 {
			continue
		}
		var response foreignWorkerResponse
		if err := json.Unmarshal(bytes.TrimSpace(line[index+len(marker):]), &response); err != nil {
			w.terminate()
			return nil, fmt.Errorf("decode %s worker response: %w", w.language, err)
		}
		if response.ID != requestID {
			continue
		}
		if response.Error != "" {
			return nil, foreignApplicationError{message: response.Error}
		}
		return response.Result, nil
	}
}

func (w *foreignWorker) close() error {
	if w == nil {
		return nil
	}
	w.callMu.Lock()
	defer w.callMu.Unlock()

	w.stateMu.Lock()
	alreadyClosed := w.closed
	w.closed = true
	w.stateMu.Unlock()
	if !alreadyClosed && w.stdin != nil {
		_ = w.stdin.Close()
	}

	select {
	case waitErr, ok := <-w.done:
		if ok && waitErr != nil {
			return fmt.Errorf("wait for %s worker: %w (stderr: %s)", w.language, waitErr, w.stderr.String())
		}
		return nil
	case <-time.After(foreignWorkerCloseGrace):
		if w.command.Process != nil {
			_ = w.command.Process.Kill()
		}
		waitErr, ok := <-w.done
		if ok && waitErr != nil {
			return fmt.Errorf("stop %s worker: %w (stderr: %s)", w.language, waitErr, w.stderr.String())
		}
		return nil
	}
}

const pythonResidentBridge = `import contextlib, hashlib, importlib, importlib.util, json, os, re, sys

_MARKER = "\x1eTELL_JSON\x1e"
_IDENT_RE = re.compile(r"^[A-Za-z][A-Za-z0-9_]*$")
_modules = {}

def _load_module(name, base_dir):
    candidate = name
    if not os.path.isabs(candidate) and (candidate.endswith(".py") or os.path.isfile(os.path.join(base_dir, candidate))):
        candidate = os.path.join(base_dir, candidate)
    if candidate.endswith(".py") or os.path.isfile(candidate):
        target = os.path.abspath(candidate)
        if target not in _modules:
            sys.path.insert(0, os.path.dirname(target))
            module_name = "_tell_resident_" + hashlib.sha1(target.encode("utf-8")).hexdigest()
            spec = importlib.util.spec_from_file_location(module_name, target)
            if spec is None or spec.loader is None:
                raise ImportError("cannot load Python module path: " + target)
            module = importlib.util.module_from_spec(spec)
            sys.modules[module_name] = module
            spec.loader.exec_module(module)
            _modules[target] = module
        return _modules[target]
    if base_dir and base_dir not in sys.path:
        sys.path.append(base_dir)
    if name not in _modules:
        _modules[name] = importlib.import_module(name)
    return _modules[name]

def _json_default(value):
    if isinstance(value, set):
        return list(value)
    raise TypeError(type(value).__name__ + " is not JSON serializable")

for _line in sys.stdin:
    try:
        _request = json.loads(_line)
        _module_name = str(_request["module"])
        _function_name = str(_request["function"])
        if not _IDENT_RE.match(_function_name) or _function_name.startswith("_"):
            raise ValueError("invalid or private Python function name: " + _function_name)
        _base_dir = os.path.abspath(_request.get("base_dir") or os.getcwd())
        with contextlib.redirect_stdout(sys.stderr):
            _module = _load_module(_module_name, _base_dir)
            _function = getattr(_module, _function_name)
            if not callable(_function):
                raise TypeError(_function_name + " is not callable")
            _args = _request.get("args") or []
            _kwargs = _request.get("kwargs") or {}
            if not isinstance(_args, list):
                raise TypeError("Python bridge positional arguments must be a list")
            if not isinstance(_kwargs, dict):
                raise TypeError("Python bridge keyword arguments must be a mapping")
            _result = _function(*_args, **_kwargs)
        _encoded = json.dumps({"id": _request["id"], "result": _result},
                              ensure_ascii=False, allow_nan=False, default=_json_default)
        sys.__stdout__.write(_MARKER + _encoded + "\n")
        sys.__stdout__.flush()
    except Exception as _error:
        try:
            _response = {"id": _request.get("id") if isinstance(_request, dict) else None,
                         "error": type(_error).__name__ + ": " + str(_error)}
            sys.__stdout__.write(_MARKER + json.dumps(_response, ensure_ascii=False) + "\n")
            sys.__stdout__.flush()
        except Exception:
            break
`

const javaScriptResidentBridge = `import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { createRequire } from "node:module";
import readline from "node:readline";

const MARKER = "\u001eTELL_JSON\u001e";
const modules = new Map();

function jsonSafe(value, seen = new WeakSet()) {
  if (value === null || typeof value === "string" || typeof value === "number" || typeof value === "boolean") return value;
  if (typeof value === "undefined" || typeof value === "function" || typeof value === "symbol" || typeof value === "bigint") {
    throw new TypeError("function returned a non-JSON value");
  }
  if (value instanceof Date) return value.toJSON();
  if (value instanceof Set) return Array.from(value, item => jsonSafe(item, seen));
  if (value instanceof Map) return Object.fromEntries(Array.from(value, ([key, item]) => [String(key), jsonSafe(item, seen)]));
  if (ArrayBuffer.isView(value)) return Array.from(value, item => jsonSafe(item, seen));
  if (seen.has(value)) throw new TypeError("function returned a circular value");
  seen.add(value);
  let result;
  if (Array.isArray(value)) result = value.map(item => jsonSafe(item, seen));
  else result = Object.fromEntries(Object.entries(value).map(([key, item]) => [key, jsonSafe(item, seen)]));
  seen.delete(value);
  return result;
}

async function loadModule(specifier, baseDir) {
  const cacheKey = baseDir + "\u0000" + specifier;
  if (modules.has(cacheKey)) return modules.get(cacheKey);
  const require = createRequire(pathToFileURL(path.join(baseDir, ".tell-polyglot.cjs")));
  let resolved = specifier;
  if (specifier.startsWith("./") || specifier.startsWith("../")) {
    resolved = pathToFileURL(path.resolve(baseDir, specifier)).href;
  } else if (!specifier.startsWith("node:")) {
    try { resolved = pathToFileURL(require.resolve(specifier)).href; }
    catch (_) {}
  }
  let imported;
  try { imported = await import(resolved); }
  catch (importError) {
    try { imported = require(specifier); }
    catch (_) { throw importError; }
  }
  modules.set(cacheKey, imported);
  return imported;
}

function reply(id, value) {
  process.stdout.write(MARKER + JSON.stringify({ id, ...value }) + "\n");
}

const input = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
for await (const line of input) {
  let request = null;
  try {
    request = JSON.parse(line);
    const baseDir = path.resolve(request.base_dir || process.cwd());
    const imported = await loadModule(String(request.module), baseDir);
    let owner = null;
    let fn = null;
    for (const candidate of [imported, imported && imported.default]) {
      if (candidate && typeof candidate[request.function] === "function") {
        owner = candidate;
        fn = candidate[request.function];
        break;
      }
    }
    if (!fn) throw new TypeError(request.function + " is not an exported function");
    const args = Array.isArray(request.args) ? [...request.args] : [];
    const kwargs = request.kwargs || {};
    if (kwargs && Object.keys(kwargs).length) args.push(kwargs);
    const result = await fn.apply(owner, args);
    if (typeof result === "undefined") throw new TypeError("function returned undefined; return a JSON-compatible value");
    reply(request.id, { result: jsonSafe(result) });
  } catch (error) {
    reply(request && request.id, { error: (error && error.name ? error.name : "Error") + ": " +
      (error && error.message ? error.message : String(error)) });
  }
}
`

func (r *runtime) foreignWorkingDirectory() string {
	if r == nil || r.filename == "" || r.filename == "-" || strings.HasPrefix(r.filename, "<") {
		return ""
	}
	directory := filepath.Dir(r.filename)
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return directory
	}
	return absolute
}

func (r *runtime) residentForeignWorker(language string) (*foreignWorker, error) {
	if r.foreignClosed {
		return nil, fmt.Errorf("Tell session is closed")
	}
	if r.foreignWorkers == nil {
		r.foreignWorkers = make(map[string]*foreignWorker)
	}
	if worker := r.foreignWorkers[language]; worker != nil && !worker.isClosed() {
		return worker, nil
	}

	var executable string
	var err error
	switch language {
	case "python":
		executable, err = foreignExecutable("TELL_PYTHON_EXECUTABLE", "python3", "python")
	case "javascript":
		executable, err = foreignExecutable("TELL_NODE_EXECUTABLE", "node")
	default:
		return nil, fmt.Errorf("unsupported foreign runtime %q", language)
	}
	if err != nil {
		return nil, err
	}
	worker, err := startForeignWorker(language, executable, r.foreignWorkingDirectory())
	if err != nil {
		return nil, err
	}
	r.foreignWorkers[language] = worker
	return worker, nil
}

func (r *runtime) callForeignWorker(language string, request map[string]any) (any, error) {
	r.foreignMu.Lock()
	worker, err := r.residentForeignWorker(language)
	r.foreignMu.Unlock()
	if err != nil {
		return nil, err
	}

	result, callErr := worker.call(request)
	if callErr != nil && worker.isClosed() {
		r.foreignMu.Lock()
		if r.foreignWorkers[language] == worker {
			delete(r.foreignWorkers, language)
		}
		r.foreignMu.Unlock()
	}
	return result, callErr
}

func closeForeignWorkerMap(workers map[string]*foreignWorker) error {
	var firstErr error
	for _, worker := range workers {
		if err := worker.close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// stopForeignWorkers terminates processes after a failed Exec without making
// the reusable Session itself terminal.
func (r *runtime) stopForeignWorkers() error {
	if r == nil {
		return nil
	}
	r.foreignMu.Lock()
	workers := r.foreignWorkers
	r.foreignWorkers = nil
	r.foreignMu.Unlock()
	return closeForeignWorkerMap(workers)
}

func (r *runtime) closeForeignSessions() error {
	if r == nil {
		return nil
	}
	r.foreignMu.Lock()
	workers := r.foreignWorkers
	r.foreignWorkers = nil
	r.foreignClosed = true
	r.foreignMu.Unlock()
	return closeForeignWorkerMap(workers)
}

func (r *runtime) registerForeignSignatures(source, filename string) {
	if r == nil {
		return
	}
	lower := strings.ToLower(source)
	hasPython := strings.Contains(lower, "use the python library called ")
	hasJS := strings.Contains(lower, "use the javascript library called ")
	if !hasPython && !hasJS {
		return
	}
	if r.sandbox != nil && r.sandbox.Enabled {
		allowPython := r.sandbox.AllowPython
		allowJS := r.sandbox.AllowJS
		if !allowPython && !allowJS {
			return
		}
		if (hasPython && !allowPython) || (hasJS && !allowJS) {
			lines := strings.Split(source, "\n")
			filtered := make([]string, 0, len(lines))
			for _, line := range lines {
				lineLower := strings.ToLower(line)
				if !allowPython && strings.Contains(lineLower, "use the python library called ") {
					continue
				}
				if !allowJS && strings.Contains(lineLower, "use the javascript library called ") {
					continue
				}
				filtered = append(filtered, line)
			}
			source = strings.Join(filtered, "\n")
		}
	}
	document, err := XRaySource(source, filename)
	if err != nil || document == nil {
		return
	}
	r.registerForeignImports(document.Imports)
}

func (r *runtime) registerForeignImports(imports []XRayImport) {
	if r == nil || len(imports) == 0 {
		return
	}
	r.foreignMu.Lock()
	defer r.foreignMu.Unlock()
	if r.foreignSignatures == nil {
		r.foreignSignatures = make(map[string]map[string]XRayFunction)
	}
	for _, imported := range imports {
		key := imported.Library + "\x00" + imported.Module
		if r.foreignSignatures[key] == nil {
			r.foreignSignatures[key] = make(map[string]XRayFunction)
		}
		for _, function := range imported.Exports {
			function.Parameters = append([]XRayParameter(nil), function.Parameters...)
			r.foreignSignatures[key][function.Name] = function
		}
	}
}

func (r *runtime) foreignSignature(library, module, name string) *XRayFunction {
	if r == nil {
		return nil
	}
	r.foreignMu.Lock()
	defer r.foreignMu.Unlock()
	functions := r.foreignSignatures[library+"\x00"+module]
	function, ok := functions[name]
	if !ok {
		return nil
	}
	copy := function
	copy.Parameters = append([]XRayParameter(nil), function.Parameters...)
	return &copy
}

func foreignJSONValue(value any) any {
	value = unwrapShapedCollection(value)
	switch collection := value.(type) {
	case []any:
		result := make([]any, len(collection))
		for index, item := range collection {
			result[index] = foreignJSONValue(item)
		}
		return result
	case tupleValue:
		result := make([]any, len(collection))
		for index, item := range collection {
			result[index] = foreignJSONValue(item)
		}
		return result
	case setValue:
		result := make([]any, len(collection))
		for index, item := range collection {
			result[index] = foreignJSONValue(item)
		}
		return result
	case map[string]any:
		result := make(map[string]any, len(collection))
		for key, item := range collection {
			result[key] = foreignJSONValue(item)
		}
		return result
	default:
		return value
	}
}

func (r *runtime) callForeignFunction(language, module, name string, signature *XRayFunction,
	args []any, named map[string]any) (any, error) {
	if err := validateForeignArguments(language, module, name, signature, args, named); err != nil {
		return nil, err
	}
	foreignArgs := make([]any, len(args))
	for index, value := range args {
		foreignArgs[index] = foreignJSONValue(value)
	}
	foreignNamed := make(map[string]any, len(named))
	for key, value := range named {
		foreignNamed[key] = foreignJSONValue(value)
	}
	request := map[string]any{
		"module": module, "function": name, "args": foreignArgs, "kwargs": foreignNamed,
		"base_dir": r.foreignWorkingDirectory(),
	}
	result, err := r.callForeignWorker(language, request)
	if err != nil {
		var applicationError foreignApplicationError
		if errors.As(err, &applicationError) {
			return nil, fail("%s call %s.%s failed: %s", language, module, name, applicationError.message)
		}
		return nil, fail("%s call %s.%s failed: %v", language, module, name, err)
	}
	result, err = shapeForeignResult(signature, result)
	if err != nil {
		return nil, fail("%s call %s.%s returned an invalid declared value: %v", language, module, name, err)
	}
	return result, nil
}

func validateForeignArguments(language, module, name string, signature *XRayFunction, args []any,
	named map[string]any) error {
	if signature == nil || !strings.EqualFold(signature.Confidence, "declared") {
		return nil
	}
	parameters := signature.Parameters
	if len(args) > len(parameters) {
		return fail("%s call %s.%s expects at most %d argument(s), got %d",
			language, module, name, len(parameters), len(args))
	}
	values := make(map[string]any, len(parameters))
	provided := make(map[string]bool, len(parameters))
	for index, value := range args {
		parameter := parameters[index]
		values[parameter.Name] = value
		provided[parameter.Name] = true
	}
	for parameterName, value := range named {
		index := -1
		for candidate := range parameters {
			if parameters[candidate].Name == parameterName {
				index = candidate
				break
			}
		}
		if index < 0 {
			return fail("%s call %s.%s has no parameter named %q", language, module, name, parameterName)
		}
		if provided[parameterName] {
			return fail("%s call %s.%s got multiple values for %q", language, module, name, parameterName)
		}
		values[parameterName] = value
		provided[parameterName] = true
	}
	for _, parameter := range parameters {
		if !provided[parameter.Name] {
			if !parameter.HasDefault && !parameter.Optional {
				return fail("%s call %s.%s is missing required argument %q",
					language, module, name, parameter.Name)
			}
			continue
		}
		if !strings.EqualFold(parameter.Confidence, "declared") || parameter.Type == "" ||
			strings.EqualFold(parameter.Type, "any") {
			continue
		}
		if err := validateForeignType(parameter.Type, values[parameter.Name]); err != nil {
			return fail("%s call %s.%s argument %q expected %s: %v",
				language, module, name, parameter.Name, parameter.Type, err)
		}
	}
	return nil
}

func validateForeignType(typeName string, value any) error {
	typeName = strings.ToLower(strings.TrimSpace(typeName))
	value = unwrapShapedCollection(value)
	if shape, err := ParseShapeDescriptor(typeName); err == nil {
		return shape.Validate(value)
	}
	if typeName == "" || typeName == "any" || typeName == "unknown" {
		return nil
	}
	switch typeName {
	case "number", "decimal":
		switch value.(type) {
		case float64, int, int32, int64, uint, uint32, uint64:
			return nil
		}
		return fmt.Errorf("got %T", value)
	case "integer", "int":
		switch number := value.(type) {
		case float64:
			if number == float64(int64(number)) {
				return nil
			}
		case int, int32, int64, uint, uint32, uint64:
			return nil
		}
		return fmt.Errorf("got %T", value)
	case "text", "string":
		if _, ok := value.(string); ok {
			return nil
		}
		return fmt.Errorf("got %T", value)
	case "boolean", "bool":
		if _, ok := value.(bool); ok {
			return nil
		}
		return fmt.Errorf("got %T", value)
	case "nothing", "none", "null", "void":
		if value == nil {
			return nil
		}
		return fmt.Errorf("got %T", value)
	case "list":
		if _, ok := value.([]any); ok {
			return nil
		}
		return fmt.Errorf("got %T", value)
	case "tuple":
		switch value.(type) {
		case []any, tupleValue:
			return nil
		}
		return fmt.Errorf("got %T", value)
	case "set":
		switch value.(type) {
		case []any, setValue:
			return nil
		}
		return fmt.Errorf("got %T", value)
	case "dictionary", "dict", "object":
		if _, ok := value.(map[string]any); ok {
			return nil
		}
		return fmt.Errorf("got %T", value)
	}
	for _, collection := range []string{"list of ", "tuple of ", "set of "} {
		if strings.HasPrefix(typeName, collection) {
			elementType := strings.TrimSpace(strings.TrimPrefix(typeName, collection))
			var items []any
			switch collection {
			case "list of ":
				items, _ = value.([]any)
			case "tuple of ":
				switch tuple := value.(type) {
				case []any:
					items = tuple
				case tupleValue:
					items = []any(tuple)
				}
			case "set of ":
				switch set := value.(type) {
				case []any:
					items = set
				case setValue:
					items = []any(set)
				}
			}
			if items == nil {
				return fmt.Errorf("got %T", value)
			}
			for index, item := range items {
				if err := validateForeignType(elementType, item); err != nil {
					return fmt.Errorf("item %d: %w", index, err)
				}
			}
			return nil
		}
	}
	if strings.HasPrefix(typeName, "dictionary of ") {
		parts := strings.SplitN(strings.TrimSpace(strings.TrimPrefix(typeName, "dictionary of ")), " to ", 2)
		dictionary, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("got %T", value)
		}
		if len(parts) == 2 {
			for key, item := range dictionary {
				if err := validateForeignType(parts[0], key); err != nil {
					return fmt.Errorf("key %q: %w", key, err)
				}
				if err := validateForeignType(parts[1], item); err != nil {
					return fmt.Errorf("value at %q: %w", key, err)
				}
			}
		}
		return nil
	}
	// Unknown or user-defined foreign annotations are advisory; X-Ray marks
	// those as declared syntax, but this bridge cannot resolve host class types.
	return nil
}

func shapeForeignResult(signature *XRayFunction, value any) (any, error) {
	if signature == nil || !strings.EqualFold(signature.ReturnConfidence, "declared") {
		return value, nil
	}
	shape, err := ParseShapeDescriptor(strings.ToLower(strings.TrimSpace(signature.ReturnType)))
	if err != nil {
		// X-Ray may report declared user-defined classes, which have no structural
		// foreign-to-Tell conversion. Preserve those values rather than guessing.
		return value, nil
	}
	converted, err := convertForeignDescriptor(shape, value)
	if err != nil {
		return nil, err
	}
	if shape.isCollection() {
		return shapeCollectionValue(converted, shape)
	}
	return converted, nil
}

func convertForeignDescriptor(shape ShapeDescriptor, value any) (any, error) {
	value = unwrapShapedCollection(value)
	if value == nil {
		if err := shape.Validate(nil); err != nil {
			return nil, err
		}
		return nil, nil
	}
	switch shape.Kind {
	case ShapeList:
		items, ok := value.([]any)
		if !ok {
			return nil, fmt.Errorf("expected list, got %T", value)
		}
		element := shapeChild(shape.Element)
		result := make([]any, len(items))
		for index, item := range items {
			converted, err := convertForeignDescriptor(element, item)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", index, err)
			}
			result[index] = converted
		}
		return result, nil
	case ShapeSet:
		items, ok := value.([]any)
		if !ok {
			if set, isSet := value.(setValue); isSet {
				items = []any(set)
			} else {
				return nil, fmt.Errorf("expected set data, got %T", value)
			}
		}
		element := shapeChild(shape.Element)
		result := make(setValue, len(items))
		for index, item := range items {
			converted, err := convertForeignDescriptor(element, item)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", index, err)
			}
			result[index] = converted
		}
		return result, nil
	case ShapeTuple:
		items, ok := value.([]any)
		if !ok {
			if tuple, isTuple := value.(tupleValue); isTuple {
				return tuple, nil
			}
			return nil, fmt.Errorf("expected tuple data, got %T", value)
		}
		result := make(tupleValue, len(items))
		for index, item := range items {
			result[index] = item
		}
		return result, nil
	case ShapeDictionary:
		dictionary, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("expected dictionary, got %T", value)
		}
		keyShape, valueShape := shapeChild(shape.Key), shapeChild(shape.Value)
		for key, item := range dictionary {
			if err := keyShape.Validate(key); err != nil {
				return nil, fmt.Errorf("key %q: %w", key, err)
			}
			converted, err := convertForeignDescriptor(valueShape, item)
			if err != nil {
				return nil, fmt.Errorf("value at %q: %w", key, err)
			}
			dictionary[key] = converted
		}
		return dictionary, nil
	default:
		if err := shape.Validate(value); err != nil {
			return nil, err
		}
		return value, nil
	}
}
