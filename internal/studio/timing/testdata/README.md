# Shared timing fixtures

These files are executed by **both** the Go suite
(`internal/studio/timing/fixtures_test.go`) and the TypeScript suite
(`web/agentd-ui/tests/studio/time.spec.ts`).

They exist because the tempo and meter math is implemented twice, and a
divergence would be near-invisible: a note would land a few milliseconds apart
depending on whether the Go agent or the browser scheduled it, and only a
golden render would notice. Adding a case here is cheaper than debugging that.

When adding a case, prefer values a musician can verify by hand (120 BPM, 4/4)
over machine-generated ones, and record *why* the case exists in `name`.

Tolerances: seconds compare to 1e-9, ticks to 1e-6. GPU-style "close enough"
does not apply — both implementations run the same double-precision arithmetic
and must agree to floating-point noise.
