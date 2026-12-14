// Chromium resolves no name but loopback, so even a page whose requests are
// not intercepted cannot reach another machine. WebKit has no such switch; it
// relies on the interception in app.ts alone.
export const loopbackOnlyResolver =
  "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1, EXCLUDE *.localhost";

/** Where Playwright serves the built UI for the run. */
export const previewPort = 4173;
export const previewURL = `http://127.0.0.1:${previewPort}`;
