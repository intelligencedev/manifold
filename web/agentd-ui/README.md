# agentd-ui

This directory contains the frontend bundled into the `manifold` container and embedded into the `manifold` binary for production-style runs.

For a normal Docker deployment from the repository root, you do not need to build this directory manually. The Docker build handles the frontend bundle.

## Local Frontend Development

Requirements:

- Node 22
- `pnpm`

If you use `nvm`, run `nvm use` from the repository root before working in this directory.

Install dependencies:

```bash
pnpm -C web/agentd-ui install
```

Run the dev server:

```bash
pnpm -C web/agentd-ui dev
```

Build the production bundle:

```bash
pnpm -C web/agentd-ui build
```

Or copy the built assets into the Go embed directory through the repository Makefile:

```bash
make frontend
```

That target installs frontend dependencies with `pnpm install --frozen-lockfile` before building and copying the embed assets.

## Orbital Cobalt UI Contract

The browser UI uses the same host-neutral Vue build that a future Wails shell can embed. Build route content from the primitives in `src/components/ui` and use semantic theme utilities rather than literal colors.

- Cobalt (`accent`) is reserved for interaction. Mint (`live`) identifies active computation, completed success uses green, and neither state fills a surface.
- Use Inter for interface text, IBM Plex Mono plus tabular numerals for mutable data, and Instrument Serif only for editorial display text at 28px or larger.
- Prefer hairline separators and stepped surfaces. Do not add glass blur, decorative glow, or drop-shadow elevation.
- Compact actions are 28–32px high; ordinary fields are 34–36px. Every icon-only action needs an accessible name and visible keyboard focus.
- A route owns its source list, primary scroller, and optional inspector. Inspectors collapse below 1180px and secondary source lists below 940px.
- Use `MStatus state="run"`, `AppButton variant="run"`, `.data`, `.tnum`, and `.unit` so live state and mutable values remain consistent.
- Motion must use the shared timings in `orbital.css` and remain understandable when `prefers-reduced-motion` disables animation.

`AppShell` publishes `data-host="web"`. A desktop host may change that to `desktop` to activate drag regions and native title-bar insets without changing route components.

## Notes

- The embedded production UI is served by `manifold` on port `32180`.
- The Vite dev server uses its own port during frontend development.
- API routes still target the running Manifold instance.
