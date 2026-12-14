import { expect, test } from "./support/app";
import { loopbackOnlyResolver } from "./support/network";
import { createServer, type ServerResponse } from "node:http";
import { readFile } from "node:fs/promises";
import ts from "typescript";

// Match WebView2's current default: LNA checks are gated off there, unlike
// standalone Chromium. CORS stays enabled and is exercised by this test, which
// is why interception is off: it would answer the preflight for the server.
// The page loads this spec's own loopback server and never the app.
// https://github.com/MicrosoftEdge/WebView2Announcements/issues/126
test.use({
  intercept: false,
  launchOptions: {
    args: ["--disable-features=LocalNetworkAccessChecks", loopbackOnlyResolver],
  },
});

test("desktop SSE uses real CORS and delivers data before completion", async ({
  page,
}) => {
  let preflight = false;
  let authenticated = false;
  let stream: ServerResponse | undefined;
  let origin = "";
  const server = createServer((req, res) => {
    if (req.url === "/") {
      res
        .writeHead(200, { "Content-Type": "text/html" })
        .end('<html data-host="desktop"><body></body></html>');
      return;
    }
    if (req.headers.origin !== origin) {
      res.writeHead(403).end();
      return;
    }
    res.setHeader("Access-Control-Allow-Origin", origin);
    if (req.method === "OPTIONS") {
      preflight =
        req.headers["access-control-request-headers"]?.includes(
          "x-manifold-desktop-token",
        ) ?? false;
      res.setHeader("Access-Control-Allow-Methods", "POST");
      res.setHeader(
        "Access-Control-Allow-Headers",
        "Content-Type, X-Manifold-Desktop-Token",
      );
      res.writeHead(204).end();
      return;
    }
    authenticated = req.headers["x-manifold-desktop-token"] === "test-secret";
    if (!authenticated) {
      res.writeHead(401).end();
      return;
    }
    stream = res;
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    res.write('data: {"type":"delta","data":"first"}\n\n');
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  try {
    const address = server.address();
    if (!address || typeof address === "string")
      throw new Error("missing address");
    origin = `http://wails.localhost:${address.port}`;
    await page.goto(origin);
    const source = await readFile(
      new URL("../src/api/desktopStream.ts", import.meta.url),
      "utf8",
    );
    const compiled = ts.transpileModule(source.replace(/^import .*\n/, ""), {
      compilerOptions: {
        target: ts.ScriptTarget.ES2022,
        module: ts.ModuleKind.ESNext,
      },
    }).outputText;
    await page.addScriptTag({
      type: "module",
      content: `const isDesktop = () => true;
      const Streams = { GetConfig: async () => ({
        baseURL: "http://127.0.0.1:${address.port}", token: "test-secret",
      }) };
      ${compiled}
      const controller = new AbortController();
      window.cancelStream = () => controller.abort();
      fetchDesktopStream('/agent/vision', {method: 'POST', headers: {'Content-Type': 'application/json', Accept: 'text/event-stream'}, body: '{}', signal: controller.signal})
        .then(async response => {
          const reader = response.body.getReader();
          window.firstChunk = new TextDecoder().decode((await reader.read()).value);
          await reader.read();
        }).catch(error => { window.streamError = error.name; });
    `,
    });
    await expect
      .poll(() => page.evaluate(() => Reflect.get(window, "firstChunk")))
      .toContain('"data":"first"');
    expect(preflight).toBe(true);
    expect(authenticated).toBe(true);
    expect(stream?.writableEnded).toBe(false);
    await page.evaluate(() => Reflect.get(window, "cancelStream")());
    await expect
      .poll(() => page.evaluate(() => Reflect.get(window, "streamError")))
      .toBe("AbortError");
  } finally {
    stream?.destroy();
    server.closeAllConnections();
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
});
