# Import X-Ray

Import X-Ray discovers the public callable surface of Python and JavaScript imports in a `.tell` source file. It extracts names, parameters, defaults, type declarations, return types, docstrings, and confidence without calling any exported foreign functions.

## CLI

```sh
tell xray examples/import_xray.tell
tell xray --json examples/import_xray.tell
tell xray --strict-types examples/import_xray.tell
tell xray --module python:statistics
tell xray --module js:node:path --json
```

The terminal view groups signatures by Tell import alias. JSON is one versioned document with `v: 1` and an `imports` array. Each import contains `alias`, `library`, `module`, `runtime_status`, optional `source_path`, `exports`, optional `used_functions`, and an optional `error`. Each export contains `name`, `parameters`, `return_type`, `return_confidence`, `confidence`, optional `docstring`, and `used`. Each parameter contains `name`, `type`, `confidence`, optional `default`, `has_default`, and `optional`.

The `--module` selector accepts `python:<module-or-.py-path>` or `js:<package-or-module-path>` and does not need a Tell source file. Use `--json` for editor integrations. `--strict-types` checks only foreign functions referenced through an imported alias in the Tell source; it exits non-zero when a used function has no discovered export signature or its complete parameter/return signature is not declared.

## Discovery and type mapping

Python inspection uses importlib, `inspect.signature`, and `typing.get_type_hints`, with a raw-annotation fallback when hint resolution fails. It supports import names and local `.py` paths. JavaScript inspection enumerates callable exports and reads sibling `.d.ts`, `.d.mts`, or `.d.cts` declarations, package `types`/`typings` metadata, and JSDoc `@param`/`@returns` tags. It also extracts parameter names from runtime function source when declarations are absent.

| Foreign metadata | Tell type |
| --- | --- |
| Python `int` / `float`, TypeScript `number` | `number` |
| Python `str`, TypeScript `string` | `text` |
| Python `bool`, TypeScript `boolean` | `boolean` |
| Python `list[T]`, TypeScript `T[]` / `Array<T>` | `list of T` |
| Python `dict`, TypeScript `Record<K,V>` / object | `dictionary` |
| Python `None`, TypeScript `void` / `undefined` | `nothing` |
| Missing or unmapped metadata | `any` |

A `declared` confidence tag means the corresponding parameter or return annotation was present in Python hints, TypeScript declarations, or JSDoc. Missing annotations are tagged `dynamic`. An explicit but unsupported annotation maps to `any` with `declared` confidence: the declaration is known, even when X-Ray cannot express its concrete type in Tell.

## Safety and caching

X-Ray never invokes the functions it discovers and never runs the Tell source file. Python/Node must load a foreign module to enumerate its exports and read its metadata; normal module initialization code can therefore execute during import. Only inspect modules you trust. Function bodies are not called. Metadata is cached by library, base directory, module path, and source/declaration modification times.

Runtime availability is reported per import. If Python or Node is absent, or a module cannot be loaded, the import remains in the JSON document with `runtime_status: "unavailable"` and an explanatory `error` rather than fabricating signatures.

## LSP autocomplete and hover

The TellC language server scans open documents for Python and JavaScript library imports. It performs debounced background `tell xray --json` refreshes and caches discovered exports by document URI and source revision. After typing an imported alias and a dot, completion offers its discovered functions with parameter snippets and Tell-style return signatures. Hover over `alias.function` shows the signature, `declared`/`dynamic` confidence, and available docstring.

The server uses `TELL_XRAY_EXECUTABLE` when set, otherwise it looks for `tell` on `PATH`. If the executable or a runtime is unavailable, normal keyword completion and diagnostics continue unchanged.

## Demo fixtures

Run `tell xray --json examples/import_xray.tell` from the repository root. The example uses Python standard-library `math` and `statistics`, and a local JavaScript module with a sibling TypeScript declaration file. It is an inspection demo: X-Ray does not run its foreign function calls.
