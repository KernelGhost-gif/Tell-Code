# Glassline Trace and Run Rewind

Glassline is the native Go runtime's bounded JSON Lines observation protocol,
consumed by Tell Studio. The current protocol version is 1. New event fields
are optional, so clients can continue to read earlier v1 streams.

## Event contract

Every record carries a protocol version, event type, and monotonically
increasing sequence number. A run emits `run.started` and `run.finished`;
program output is represented by `stdout`; each executed source statement
emits a `statement`; failures emit `run.error`. A configured event ceiling
reserves room for a truncation marker and final run status.

Statement/stdout records executed in a loop may include:

- `loop_id`: stable, non-zero identity for the active loop in this run.
- `iteration`: one-based iteration number of that loop.
- `loop_path`: the complete outer-to-inner list of loop IDs and iteration
  numbers. This disambiguates an inner-loop iteration repeated by different
  outer-loop iterations. The legacy pair describes the innermost loop.

Statement records include the visible binding snapshot after execution and a
sorted `changes` array. Each change is `added`, `changed`, or `removed`,
with the available before/after binding snapshots. A binding includes a
display-safe value preview, runtime type, collection shape when applicable,
and a deterministic fingerprint.

## Fingerprint and resource bounds

Fingerprints use deterministic traversal and a fixed node/depth budget. Lists,
tuples, dictionaries, sets, and instance fields contribute their contents,
so a same-length indexed mutation is detectable even when the preview and
collection shape remain identical. Very large or deeply nested values are
represented by a bounded prefix/depth marker; cyclic references terminate at
the depth ceiling. A fingerprint is an observation token, not a reversible
serialization or cryptographic identity proof.

The default trace budget is 5,000 records. The CLI accepts
`tell trace --jsonl --max-events N program.tell`. Tracing has additional
execution cost because it captures binding snapshots and computes fingerprints;
the ordinary interpreter path does not perform this work when tracing is off.

## Studio semantics and limits

Studio uses loop paths to correlate repeated statement occurrences and binding
fingerprints/deltas to explain differences between saved runs. Source-line
lenses display the most recent event for a line; the timeline shows recent
events and loop iteration/delta counts.

Run Rewind restores a persisted completed-run record and compares it with
another record. It does not reverse an executing VM, reconstruct a complete
heap, resume a previous instruction pointer, or undo file, network, process,
Python, or JavaScript side effects. Tell execution remains unsandboxed; this
trace protocol is observability, not a capability or isolation boundary.
