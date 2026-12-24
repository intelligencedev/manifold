import { describe, expect, it } from "vitest";
import {
  fieldsOf,
  missingInputs,
  nextRowId,
  nextVersion,
  placeholders,
  rowErrors,
  textOf,
  valueOf,
} from "@/lib/workshop/examples";

describe("examples and the places they fill", () => {
  it("finds the places of a prompt once each", () => {
    expect(placeholders("{{ name }}, {{q}} and {{name}} {{}}")).toEqual([
      "name",
      "q",
    ]);
    expect(
      missingInputs("{{a}} {{b}}", { id: "1", inputs: { a: "" } }),
    ).toEqual(["b"]);
    expect(missingInputs("{{a}}")).toEqual(["a"]);
  });

  it("keeps the kind of a value that is edited as text", () => {
    expect(textOf([1, 2])).toBe("[\n  1,\n  2\n]");
    expect(textOf(null)).toBe("");
    expect(valueOf("[3]", [1])).toEqual([3]);
    expect(valueOf("[3", [1])).toBe("[3");
    expect(valueOf("42", "a")).toBe("42");
    expect(valueOf("42", 1)).toBe(42);
  });

  it("names rows and finds clashes", () => {
    const rows = [
      { id: "example-3", inputs: { a: 1 } },
      { id: "x", inputs: { b: 1 } },
    ];
    expect(nextRowId(rows)).toBe("example-4");
    expect(fieldsOf(rows)).toEqual(["a", "b"]);
    expect(rowErrors(rows)).toBe("");
    expect(rowErrors([...rows, rows[1]])).toBe("Two examples are called “x”.");
    expect(rowErrors([{ id: " ", inputs: {} }])).toBe(
      "Every example needs a name.",
    );
  });

  it.each([
    [undefined, "1.0"],
    ["1.1", "1.2"],
    ["1.0.9", "1.0.10"],
    ["v3", "v4"],
    ["draft", "draft.1"],
  ])("follows version %s with %s", (last, next) => {
    expect(nextVersion(last)).toBe(next);
  });
});
