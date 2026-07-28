# Bundled fonts

The production bundle self-hosts its fonts through the pinned Fontsource packages in `package.json`; Vite copies the referenced WOFF/WOFF2 files into the build and no runtime font request leaves the application.

- Inter — SIL Open Font License 1.1 (`@fontsource/inter`)
- IBM Plex Mono — SIL Open Font License 1.1 (`@fontsource/ibm-plex-mono`)
- Instrument Serif — SIL Open Font License 1.1 (`@fontsource/instrument-serif`)

The corresponding package license files are installed under `node_modules/@fontsource/*/LICENSE` and remain the canonical redistribution notices.
