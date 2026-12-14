// Package rollup applies the counting rules of the signal contract. It is the
// one place where recorded events become run counts, success rates, token
// totals, latency distributions and cost estimates, so every view of the
// same events shows the same numbers.
//
// The package imports the standard library and internal/signals only. It
// holds no storage and starts nothing. [Summary] is the reference reducer: a
// local store that aggregates differently is tested against it.
package rollup
