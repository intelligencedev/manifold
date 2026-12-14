# Manifold desktop interface

The Wails v3 host embeds this Vue application. See [Contributing](../../CONTRIBUTING.md)
for setup, pnpm checks, binding generation and native verification. Run
`make frontend` from the root to build and refresh the embedded assets.
Playwright uses disposable fixtures. Keep model credentials and real profiles
out of test runs.

Overview has a fixed layout. Test each panel with empty, partial, failed
and populated data at the supported widths and in the native webviews.

## Orbital Cobalt UI Contract

Build route content from the primitives in `src/components/ui` and use semantic theme utilities rather than literal colors.

- Cobalt (`accent`) is reserved for interaction. Mint (`live`) identifies active computation, completed success uses green, and neither state fills a surface.
- Use Inter for interface text, IBM Plex Mono plus tabular numerals for mutable data, and Instrument Serif only for editorial display text at 28px or larger.
- Prefer hairline separators and stepped surfaces. Do not add glass blur, decorative glow, or drop-shadow elevation.
- Compact actions are 28–32px high; ordinary fields are 34–36px. Every icon-only action needs an accessible name and visible keyboard focus.
- A route owns its source list, primary scroller, and optional inspector. Inspectors collapse below 1180px and secondary source lists below 940px.
- Use `MStatus state="run"`, `AppButton variant="run"`, `.data`, `.tnum`, and `.unit` so live state and mutable values remain consistent.
- Motion must use the shared timings in `orbital.css` and remain understandable when `prefers-reduced-motion` disables animation.
