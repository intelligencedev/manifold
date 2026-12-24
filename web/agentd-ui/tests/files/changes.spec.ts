import { describe, expect, it } from "vitest";
import type { FileChange } from "@/api/runs";
import {
  byPath,
  canPutBack,
  changeWords,
  diffLines,
  insideProject,
  putBack,
} from "@/lib/files/changes";


const change = (over: Partial<FileChange> = {}): FileChange => ({
  path: "a.go",
  did: "changed",
  agent: "coder",
  runId: "r2",
  run: "Fix it",
  at: "2026-12-22T10:00:00Z",
  edits: [{ before: "one", after: "two" }],
  undo: true,
  ...over,
});

it.each([
  ["a/b.go", "", "a/b.go"],
  ["./a//b.go", "", "a/b.go"],
  ["/work/app/a.go", "/work/app/", "a.go"],
  ["C:\\work\\a.go", "C:\\work", "a.go"],
  ["/elsewhere/a.go", "/work/app", ""],
  ["/work/application/a.go", "/work/app", ""],
  ["../a.go", "/work", ""],
  ["a/../b.go", "", "b.go"],
  ["~/a.go", "", ""],
])("places %s of %s", (path, root, want) => {
  expect(insideProject(path, root)).toBe(want);
});

describe("changes by file", () => {
  it("keeps everything the newest run did, oldest first", () => {
    const [file, ...rest] = byPath([
      change({ edits: [{ before: "two", after: "three" }] }),
      change({ did: "added", edits: [{ before: "", after: "two" }] }),
      change({ runId: "r1", run: "Older" }),
    ]);
    expect(rest).toEqual([]);
    expect(file.steps.map((step) => step.did)).toEqual(["added", "changed"]);
    expect(changeWords(file)).toBe("Added by coder in “Fix it”");
  });

  it("leaves out files of other places and names an unknown agent", () => {
    const files = byPath(
      [
        change({ path: "/etc/hosts" }),
        change({ did: "deleted", agent: undefined }),
      ],
      "/work",
    );
    expect(files).toHaveLength(1);
    expect(changeWords(files[0])).toBe("Deleted by an agent in “Fix it”");
  });
});

describe("putting a file back", () => {
  const back = (text: string, ...changes: FileChange[]) =>
    putBack(text, byPath(changes)[0]);

  it("reverses every edit, the last one first", () => {
    expect(
      back(
        "x three y",
        change({ edits: [{ before: "two", after: "three" }] }),
        change({ edits: [{ before: "one", after: "two" }] }),
      ),
    ).toEqual({ text: "x one y" });
  });

  it("keeps signs that mean something in a replacement", () => {
    expect(
      back("two", change({ edits: [{ before: "$& $1", after: "two" }] })),
    ).toEqual({ text: "$& $1" });
  });

  it.each([
    ["the text is gone", "x"],
    ["the text is there twice", "two two"],
  ])("does nothing when %s", (_, text) => {
    expect(back(text, change())).toBeUndefined();
  });

  it("does not guess where removed text was", () => {
    expect(
      back("x", change({ edits: [{ before: "one", after: "" }] })),
    ).toBeUndefined();
  });

  it("deletes a file that was added, unless someone went on with it", () => {
    const added = change({
      did: "added",
      edits: [{ before: "", after: "new\n" }],
    });
    expect(back("new", added)).toBe("delete");
    expect(back("new and mine", added)).toBeUndefined();
  });

  it("does not promise more than it can", () => {
    const wrote = change({ did: "wrote", undo: undefined });
    expect(canPutBack(byPath([wrote])[0])).toBe(false);
    expect(back("two", wrote)).toBeUndefined();
  });
});

describe("the lines of a change", () => {
  it("shows what went and what came, with two lines around it", () => {
    expect(
      diffLines({
        before: "1\n2\n3\na\n4\n5\n6",
        after: "1\n2\n3\nb\n4\n5\n6",
      }),
    ).toEqual([
      { kind: "same", text: "2" },
      { kind: "same", text: "3" },
      { kind: "gone", text: "a" },
      { kind: "new", text: "b" },
      { kind: "same", text: "4" },
      { kind: "same", text: "5" },
    ]);
  });

  it("does not count a repeated line twice", () => {
    expect(diffLines({ before: "a", after: "a\na" })).toEqual([
      { kind: "same", text: "a" },
      { kind: "new", text: "a" },
    ]);
  });

  it("stops after a while and says so", () => {
    const lines = diffLines({ before: "", after: "x\n".repeat(9) }, 4);
    expect(lines).toHaveLength(5);
    expect(lines.at(-1)).toEqual({ kind: "more", text: "and 5 more lines" });
  });
});
