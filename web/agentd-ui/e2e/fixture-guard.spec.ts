import { expect, test } from "./support/app";

// The rest of the suite depends on what these three tests show: a page under
// test cannot talk to anything but the fixture.

test("refuses a request to any origin but the preview server", async ({
  page,
  backend,
}) => {
  await page.goto("/setup");

  const outcomes = await page.evaluate(async () => {
    const attempt = (url: string) =>
      fetch(url, { mode: "no-cors" }).then(
        () => "reached",
        () => "refused",
      );
    return {
      // Another port on this machine is where a running Manifold would be.
      loopback: await attempt("http://127.0.0.1:9/api/status"),
      internet: await attempt("https://example.com/"),
    };
  });

  expect(outcomes).toEqual({ loopback: "refused", internet: "refused" });
  expect(backend.takeRefused()).toEqual([
    "GET http://127.0.0.1:9/api/status",
    "GET https://example.com/",
  ]);
});

test("answers an unstubbed backend call as an empty install would", async ({
  page,
}) => {
  await page.goto("/setup");

  const answers = await page.evaluate(async () => {
    const read = async (path: string, method = "GET") => {
      const response = await fetch(path, { method });
      return {
        status: response.status,
        type: response.headers.get("content-type"),
        body: await response.text(),
      };
    };
    return {
      list: await read("/api/projects"),
      write: await read("/api/projects", "POST"),
      setup: await read("/api/setup/status"),
    };
  });

  // Never the preview server's index.html, which is what it serves for any
  // path it does not know.
  expect(answers.list).toEqual({
    status: 200,
    type: "application/json",
    body: "[]",
  });
  expect(answers.write.status).toBe(204);
  expect(JSON.parse(answers.setup.body)).toEqual({ ready: true });
});

test.describe("without interception", () => {
  // The Chromium project launches with the loopback-only resolver rule.
  test.use({ intercept: false });

  test("Chromium resolves no host outside the loopback", async ({
    page,
    browserName,
  }) => {
    test.skip(
      browserName !== "chromium",
      "the resolver rule is a Chromium flag",
    );
    // A static file, so no application code runs while nothing is intercepted.
    await page.goto("/realtime-capture-worklet.js");

    const failure = await page.evaluate(() =>
      fetch("https://example.com/", { mode: "no-cors" }).then(
        () => "reached",
        (error: Error) => error.message,
      ),
    );

    expect(failure).toBe("Failed to fetch");
    const response = await page
      .goto("https://example.com/")
      .catch((error: Error) => error.message);
    expect(response).toContain("ERR_NAME_NOT_RESOLVED");
  });
});
