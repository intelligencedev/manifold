import { describe, expect, it } from "vitest";
import type { ExperimentSpec, Run, RunResult } from "@/api/playground";
import {
  answerTime,
  compare,
  headline,
  isActiveRun,
  plainError,
} from "@/lib/workshop/compare";

const spec = (ids = ["a", "b"]): ExperimentSpec => ({
  id: "e",
  name: "Greeting",
  datasetId: "d",
  createdAt: "",
  variants: ids.map((id) => ({ id, promptVersionId: `v-${id}`, model: "m" })),
});
const run = (status: Run["status"] = "completed"): Run => ({
  id: "r",
  experimentId: "e",
  status,
  createdAt: "",
  plan: {
    shards: [
      {
        id: "s",
        rows: [
          { id: "ada", inputs: { question: "I am Ada" } },
          { id: "broken", inputs: { text: "Kim" } },
        ],
        variants: [
          {
            id: "a",
            promptVersionId: "v-a",
            model: "m",
            promptTemplate: "Say {{question}}",
          },
        ],
      },
    ],
  },
});
const result = (
  rowId: string,
  variantId: string,
  more: Partial<RunResult> = {},
): RunResult => ({
  id: rowId + variantId,
  runId: "r",
  rowId,
  variantId,
  output: "Hi",
  ...more,
});
const scored = (rowId: string, variantId: string, score: number) =>
  result(rowId, variantId, { scores: { "judge/accuracy": score } });

describe("comparing versions", () => {
  it("puts answers beside each other and names the winner", () => {
    const table = compare(spec(), run(), [
      scored("ada", "a", 0.2),
      scored("ada", "b", 1),
    ]);
    expect(table.lines.map((line) => line.row.id)).toEqual(["ada", "broken"]);
    expect(table.lines[0].cells.map((cell) => cell?.good)).toEqual([
      false,
      true,
    ]);
    expect(table.lines[1].cells).toEqual([undefined, undefined]);
    expect(table.best?.letter).toBe("B");
    expect(headline(table, run())).toBe("Version B does better");
  });

  it("does not let a version win by failing on the hard examples", () => {
    const table = compare(spec(), run(), [
      scored("ada", "a", 0.9),
      scored("broken", "a", 0.9),
      scored("ada", "b", 1),
      result("broken", "b", { error: "provider execute: timeout" }),
    ]);
    expect(table.best?.letter).toBe("A");
    expect(table.lines[1].cells[1]?.words).toBe("Timeout");
  });

  it("names what an example lacks", () => {
    const failure = {
      error: "render template: unbound placeholders remain in template",
    };
    const table = compare(spec(), run(), [
      result("broken", "a", failure),
      result("broken", "b", failure),
    ]);
    expect(table.lines[1].cells[0]).toMatchObject({
      failed: true,
      missing: ["question"],
      words: "This example has no “question”, so the prompt cannot be filled.",
    });
    // Without the text of the version there is nothing to name.
    expect(table.lines[1].cells[1]?.missing).toEqual([]);
  });

  it.each([
    ["running", [], "Waiting for the first answer"],
    ["running", [scored("ada", "a", 1)], "1 of 4 answers so far"],
    ["completed", [], "No answers came back"],
    [
      "completed",
      [scored("ada", "a", 1), scored("ada", "b", 1)],
      "Both versions do equally well",
    ],
    [
      "completed",
      [result("ada", "a"), result("ada", "b")],
      "2 versions side by side",
    ],
  ] as const)("says what a %s run shows", (status, results, words) => {
    const current = run(status);
    expect(headline(compare(spec(), current, [...results]), current)).toBe(
      words,
    );
  });

  it("counts good answers when there is one version", () => {
    const one = compare(spec(["a"]), run(), [
      scored("ada", "a", 1),
      scored("broken", "a", 0),
    ]);
    expect(one.best).toBeUndefined();
    expect(headline(one, run())).toBe("1 of 2 answers is good");
    expect(
      headline(compare(spec(["a"]), run(), [result("ada", "a")]), run()),
    ).toBe("1 answer");
  });

  it("uses the examples and the answers when a run kept no plan", () => {
    const old = { ...run(), plan: { shards: [] } };
    const table = compare(
      spec(["a"]),
      old,
      [result("gone", "a", { expected: "x" })],
      [{ id: "ada", inputs: {} }],
    );
    expect(table.lines.map((line) => line.row.id)).toEqual(["ada", "gone"]);
  });

  it("says times and errors plainly", () => {
    expect(answerTime(820_000_000)).toBe("0.8 s");
    expect(answerTime(12_400_000_000)).toBe("12 s");
    expect(answerTime()).toBe("");
    expect(
      plainError("all 2 rows failed; first error: provider execute: no key"),
    ).toBe("No key");
    expect(isActiveRun({ status: "pending" })).toBe(true);
    expect(isActiveRun()).toBe(false);
  });
});
