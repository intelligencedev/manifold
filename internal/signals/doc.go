// Package signals is the contract between the code that does work and the
// code that observes it. A producer reports a typed [Event] to a [Recorder] at
// a named lifecycle point. Everything else (logs, metrics, traces, storage,
// export) is built from those events on the adapter side, in
// internal/observability.
//
// # Rules for this package
//
// It imports the standard library only, and nothing in Manifold. A test in
// this package fails when that stops being true. A producer that imports it
// therefore gains no logging, tracing, storage or exporter dependency.
//
// The set of events is closed. Each event is a struct whose fields are fixed
// enums, counts, durations and opaque identifiers. There is no free-text
// field, no map and no error value, so a prompt, a path, a URL or a provider
// message has no place to go. Add a field only with a catalog row and a test.
//
// # Rules for producers
//
// Receive a Recorder through a constructor and store it as given; use
// [OrDiscard] so a nil recorder is safe. Record each lifecycle point exactly
// once, on every return path. Put the run, the task and the attempt in the
// context with [WithCorrelation] and pass that context down; never copy
// identifiers into event fields. Measure durations with one monotonic clock in
// one process (time.Since). Classify an error into an [ErrorCode]; never pass
// its text.
//
// # Rules for recorders
//
// Record is called on hot paths. It must not block on I/O, must not panic,
// must be safe for concurrent use, and must read what it needs from the
// context before it returns. A recorder that cannot keep up drops and counts;
// it never slows the producer.
//
// # Versioning
//
// [SchemaVersion] names this contract. Adding an event, an enum value or an
// optional field keeps the version. Renaming or removing one, changing what a
// field means, changing a unit or changing [DurationBuckets] raises it.
//
// The catalog returned by [Catalog] is the list of quantities that may be
// derived from the events, with their units, dimensions, aggregation,
// retention, privacy class and the place in the app that shows them. The
// counting rules are implemented once, in internal/observability/rollup.
package signals

// SchemaVersion is the version of the event contract in this package.
const SchemaVersion = 1
