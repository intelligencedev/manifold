import { connect } from "node:net";
import { expect, it } from "vitest";
import { takeConsoleMessages } from "./support/consoleGuard";
import {
  permitLoopbackFixture,
  takeUnexpectedNetworkCalls,
} from "./support/networkGuard";

it("records requests even when the caller handles the error, without credentials or queries", async () => {
  const url = "http://127.0.0.1:9/api/status?token=secret";
  await expect(fetch(url)).rejects.toThrow("Unexpected network call");
  const xhr = new XMLHttpRequest();
  xhr.open("POST", url);
  expect(() => xhr.send()).toThrow("Unexpected network call");
  const error = await new Promise<Error>((resolve) => {
    connect(9, "127.0.0.1").once("error", resolve);
  });
  expect(error.message).toContain("Unexpected network call");
  expect(
    takeUnexpectedNetworkCalls().map(({ via, target }) => [via, target]),
  ).toEqual([
    ["fetch", "GET http://127.0.0.1:9/api/status"],
    ["xhr", "POST http://127.0.0.1:9/api/status"],
    ["socket", "127.0.0.1:9"],
  ]);
});

it.each([
  "http://example.org:90",
  "http://127.0.0.1",
  "http://127.0.0.1:9000/path",
  "https://127.0.0.1:9000",
])("rejects unsafe fixture address %s", (address) => {
  expect(() => permitLoopbackFixture(address)).toThrow("fixture endpoint");
});

it("captures warnings and errors for teardown", () => {
  console.warn("warning");
  console.error("failure");
  expect(takeConsoleMessages().map(({ level, text }) => [level, text])).toEqual(
    [
      ["warn", "warning"],
      ["error", "failure"],
    ],
  );
});
