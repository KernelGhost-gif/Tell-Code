# Security

Tell is a general-purpose interpreter with an opt-in capability sandbox in the native Go interpreter. By default, only run programs you trust.

## Execution effects

Tell programs can read, write, and append files relative to the process working directory. The runtimes expose allowlisted standard-library modules, and the Python/JavaScript bridges execute host Python or Node.js modules with the current process privileges. Ordinary execution has no filesystem isolation, network isolation, privilege separation, or operating-system sandbox. Python attribute access is restricted for underscore-prefixed names and Tell class instances hide their host storage (including through `Tell obj to method`), but this is not a security boundary against malicious source.

Local `.tell` imports execute source files with the same process privileges as the importing program. Module paths are resolved relative to the importing file, and imports are cached for the interpreter session; this does not provide dependency verification or isolation.

## Opt-in sandbox (native Go interpreter)

The native Go interpreter supports `--sandbox`, `--allow-read`, `--allow-write`, `--allow-python`, `--allow-js`, `--allow-foreign`, and `--timeout`. These flags are not currently enforced by `.tbc` bytecode execution, `--engine jit`, or the deprecated Python runtime.

**Known gap:** Import X-Ray currently runs during `Session.Exec`, module loading, `tell build`, and LSP completion/hover (`native/cmd/tell/lsp.go` and `TellC/src/lsp.cpp`). Because X-Ray imports foreign `.py`/`.js` modules to inspect signatures, untrusted files containing `Use the Python library called ...` or `Use the JavaScript library called ...` can execute foreign module code before sandbox policy checks run or merely when opened/inspected in an editor. Treat untrusted `.tell` projects as untrusted code until X-Ray is gated behind explicit opt-in or static parsing.

## Resource controls

Both runtimes default to a maximum active Tell function-call depth of 64 and a maximum of 1,000,000 iterations per loop/range. Use `--max-call-depth` and `--max-loop-iterations` to set positive per-run values, or the corresponding Python/Go runtime API options. These controls do not cap memory, source size, time spent in a single operation, or work performed inside a native/library call. Raising the limits increases resource exposure.

## Package installation

`tell pkg` wraps the external [Luna](https://github.com/Neonwave175/Luna) package manager using a curated recipe catalogue (`native/cmd/tell/package_registry.json`). Catalogue recipes clone upstream git repositories and execute build/install commands without pinned commit hashes or signature verification, and `tell pkg` does not isolate installed packages.

## Reporting issues

Until a security contact and response process are established, report suspected vulnerabilities privately to the repository owner rather than publishing exploit details in an issue.
