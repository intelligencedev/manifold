import { test as base, expect, type Request } from "@playwright/test";

// Every spec imports `test` from here. The page it gets can load the built UI
// from the preview server Playwright started and nothing else:
//
// - A request to any other origin is refused and fails the test, so no spec
//   can reach a running Manifold, a model provider or the internet.
// - A backend request no spec answered gets the answer of an empty, set-up
//   install. Without this the preview server answers every unknown path with
//   index.html and status 200, the app reads HTML where it expects a list, and
//   which view breaks first depends on which response arrives first.
//
// A spec's own `page.route` handlers are consulted before these.

/** Same-origin paths the desktop host serves from Go, not from the bundle. */
const backendPath = /^\/(api|stt|tts|audio|auth|wails)(\/|$)/;

const answers: Record<string, unknown> = {
  "GET /api/setup/status": { ready: true },
  "GET /api/provider-oauth/accounts": { accounts: [] },
  "GET /api/me": { name: "Operator" },
};

function emptyInstallAnswer(request: Request) {
  const { pathname } = new URL(request.url());
  const known = answers[`${request.method()} ${pathname}`];
  if (known !== undefined) return { json: known };
  // Most reads are lists. The few that return one object are read field by
  // field, and an empty list has none of the fields: both mean "nothing yet".
  if (request.method() === "GET") return { json: [] };
  return { status: 204, body: "" };
}

export interface Backend {
  /** Hands over the requests refused so far; the test then answers for them. */
  takeRefused(): string[];
}

interface Options {
  /**
   * Interception answers CORS preflights itself, so the one spec that needs
   * the browser's real preflight turns it off and loads only its own server.
   */
  intercept: boolean;
}

export const test = base.extend<Options & { backend: Backend }>({
  intercept: [true, { option: true }],
  backend: [
    async ({ context, baseURL, intercept }, use) => {
      const fixtureOrigin = new URL(baseURL!).origin;
      const refused: string[] = [];

      if (intercept) {
        await context.route(/^https?:/, async (route) => {
          const request = route.request();
          const url = new URL(request.url());
          if (url.origin !== fixtureOrigin) {
            refused.push(`${request.method()} ${url.origin}${url.pathname}`);
            await route.abort("blockedbyclient");
            return;
          }
          if (backendPath.test(url.pathname)) {
            await route.fulfill(emptyInstallAnswer(request));
            return;
          }
          await route.fallback();
        });
        await context.routeWebSocket(/.*/, async (socket) => {
          refused.push(`WebSocket ${socket.url()}`);
          await socket.close();
        });
      }

      await use({ takeRefused: () => refused.splice(0) });

      expect(refused, "the page tried to leave the test fixture").toEqual([]);
    },
    { auto: true },
  ],
});

export { expect };
