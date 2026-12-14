// A warning or error printed during a unit test is a finding: a Vue warning,
// a jsdom "not implemented" notice or a failure path nobody asserted. The
// message is kept here instead of printed and the hooks in setupTests.ts fail
// the test that produced it.
//
// A test that exercises a logging path on purpose says so with
// `vi.spyOn(console, "error").mockImplementation(() => {})` and asserts the
// call. Spies are restored after every test, so the allowance ends there.
import { format } from "node:util";
import { expect } from "vitest";

export interface ConsoleMessage {
  level: "warn" | "error";
  text: string;
  test: string;
}

const messages: ConsoleMessage[] = [];
let installed = false;

export function installConsoleGuard() {
  if (installed) return;
  installed = true;
  for (const level of ["warn", "error"] as const) {
    console[level] = (...args: unknown[]) => {
      messages.push({
        level,
        text: format(...args),
        test: expect.getState().currentTestName ?? "(outside a test)",
      });
    };
  }
}

/** Returns the messages seen since the last time this was asked. */
export function takeConsoleMessages(): ConsoleMessage[] {
  return messages.splice(0);
}

export function describeConsoleMessages(seen: ConsoleMessage[]): string {
  const lines = seen.map(
    (message) =>
      `  console.${message.level} (during: ${message.test})\n    ${message.text.split("\n").slice(0, 6).join("\n    ")}`,
  );
  return [
    "Unit tests must not print warnings or errors. Fix the cause, or spy on the console and assert the message:",
    ...lines,
  ].join("\n");
}
