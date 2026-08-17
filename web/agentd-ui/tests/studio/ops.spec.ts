import { readFileSync, readdirSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

import {
  CANVAS_NODE_MOVE,
  CLIP_UPDATE,
  GRAPH_NODE_SET_PARAMS,
  NOTES_ADD,
  NOTES_REMOVE,
  OPS_BATCH,
  PROJECT_RENAME,
  TRACK_REMOVE,
  applyOps,
  cloneProject,
  validateProject,
  type Op,
} from "@/lib/studio/model";
import type { StudioProject } from "@/types/studio";

/**
 * The fixtures in `internal/studio/ops/testdata/` are executed by this suite
 * *and* by the Go suite in `internal/studio/ops/conformance_test.go`. They are
 * the contract that keeps the two reducers from drifting; see that directory's
 * README.
 *
 * A case is either:
 *   - a success case, giving `expect_doc` and optionally `expect_inverse`, or
 *   - a rejection case, giving `expect_error` (a substring of the message).
 *
 * Vitest runs from `web/agentd-ui`, so the fixtures live two levels up.
 */
const FIXTURE_DIR = path.resolve(
  process.cwd(),
  "../../internal/studio/ops/testdata",
);

interface ConformanceCase {
  name: string;
  /**
   * What the case is protecting. Fixtures outlive the person who wrote them,
   * and a bare input/output pair does not say what breaking it would mean.
   */
  why: string;
  doc: StudioProject;
  ops: Op[];
  expect_doc?: StudioProject;
  expect_inverse?: Op[];
  expect_error?: string;
}

function fixtureFiles(): string[] {
  let entries: string[];
  try {
    entries = readdirSync(FIXTURE_DIR);
  } catch (err) {
    throw new Error(
      `shared operation fixtures could not be read from ${FIXTURE_DIR}: ${String(err)}`,
    );
  }
  const files = entries.filter((entry) => entry.endsWith(".json")).sort();
  // An empty conformance suite reports green while proving nothing, which is
  // worse than no suite at all.
  if (files.length === 0) {
    throw new Error(`no fixture files found in ${FIXTURE_DIR}`);
  }
  return files;
}

function loadCases(file: string): ConformanceCase[] {
  const raw = readFileSync(path.join(FIXTURE_DIR, file), "utf8");
  const fixture = JSON.parse(raw) as { cases?: ConformanceCase[] };
  const cases = fixture.cases ?? [];
  if (cases.length === 0) {
    throw new Error(`${file} has no cases`);
  }
  return cases;
}

/** A structural snapshot, used to prove the input document is never mutated. */
function snapshot<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

function runConformanceCase(tc: ConformanceCase): void {
  expect(tc.why, "every fixture case must say what it protects").toBeTruthy();

  const doc = tc.doc;
  const before = snapshot(doc);

  if (tc.expect_error) {
    let thrown: unknown;
    expect(() => {
      try {
        applyOps(doc, ...tc.ops);
      } catch (err) {
        thrown = err;
        throw err;
      }
    }).toThrow();
    expect(String((thrown as Error).message)).toContain(tc.expect_error);
    // Atomicity: a rejected sequence leaves nothing behind.
    expect(doc).toStrictEqual(before);
    return;
  }

  const { doc: got, inverse } = applyOps(doc, ...tc.ops);

  // Compare structurally rather than as language values: the Go reducer is held
  // to the same fixture, and only the wire form is common to both.
  expect(got).toStrictEqual(tc.expect_doc);
  if (tc.expect_inverse) {
    expect(inverse).toStrictEqual(tc.expect_inverse);
  }

  // Purity: the caller's document is untouched, because undo history holds it.
  expect(doc).toStrictEqual(before);

  // Every success case also has to round-trip, whether or not it declares an
  // expected inverse. This is the property that makes undo trustworthy, so it
  // is checked everywhere rather than only where someone remembered to ask.
  const { doc: restored } = applyOps(got, ...inverse);
  expect(
    restored,
    "applying the inverse must restore the original document",
  ).toStrictEqual(before);
}

describe("shared operation conformance fixtures", () => {
  const files = fixtureFiles();

  it("finds the shared fixture files", () => {
    expect(files.length).toBeGreaterThan(0);
  });

  for (const file of files) {
    describe(file, () => {
      const cases = loadCases(file);

      it(`${file} declares at least one case`, () => {
        expect(cases.length).toBeGreaterThan(0);
      });

      for (const tc of cases) {
        it(tc.name, () => {
          runConformanceCase(tc);
        });
      }
    });
  }
});

// ---------------------------------------------------------------------------
// Focused tests for behavior the fixtures do not reach.
// ---------------------------------------------------------------------------

/** The document the fixtures start from, kept in step with generate_test.go. */
function song(): StudioProject {
  return {
    schema: 1,
    id: "song-1",
    name: "Fixture",
    manifold_project_id: "",
    settings: {
      sample_rate: 48000,
      ppq: 960,
      key: { root: 0, scale: "major" },
      loop: { start_tick: 0, end_tick: 0, enabled: false },
    },
    tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
    time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
    tracks: [
      {
        id: "track-1",
        name: "Lead",
        kind: "instrument",
        nodes: { input: "in-1", instrument: "syn-1", channel: "ch-1" },
      },
    ],
    graph: {
      nodes: [
        { id: "in-1", type: "io.track_in", track_id: "track-1", realm: "rt" },
        {
          id: "syn-1",
          type: "inst.polysynth",
          track_id: "track-1",
          params: { cutoff: 1200, resonance: 0.3 },
          realm: "rt",
        },
        { id: "ch-1", type: "mix.channel", track_id: "track-1", realm: "rt" },
      ],
      edges: [],
    },
    arrangement: {
      clips: [
        {
          id: "clip-1",
          track_id: "track-1",
          kind: "midi",
          start_tick: 0,
          length_tick: 3840,
          midi: {
            notes: [
              { id: "n1", tick: 0, length_tick: 480, pitch: 60, velocity: 100 },
              {
                id: "n2",
                tick: 480,
                length_tick: 480,
                pitch: 64,
                velocity: 90,
              },
              {
                id: "n3",
                tick: 960,
                length_tick: 480,
                pitch: 67,
                velocity: 80,
              },
            ],
          },
        },
      ],
      markers: [],
      sections: [],
      automation: [],
    },
    assets: [],
    canvas: { nodes: {} },
    meta: { version: 1 },
  };
}

describe("applyOps", () => {
  it("rejects an operation it does not know", () => {
    expect(() => applyOps(song(), { op: "not.an.op", args: {} })).toThrow(
      /unknown operation/,
    );
  });

  it("rejects an operation with no arguments", () => {
    expect(() => applyOps(song(), { op: PROJECT_RENAME })).toThrow(
      /requires args/,
    );
  });

  it("leaves the document untouched when a later operation fails", () => {
    const doc = song();
    const before = snapshot(doc);
    expect(
      () =>
        applyOps(
          doc,
          { op: PROJECT_RENAME, args: { name: "Should not survive" } },
          { op: TRACK_REMOVE, args: { id: "track-1" } },
        ),
      // Refused by validation at the batch boundary rather than by a
      // per-operation guard, so that a batch and its inverse stay equally
      // applicable. See removeTrack.
    ).toThrow(/references unknown track/);
    expect(doc).toStrictEqual(before);
  });

  it("restores non-contiguous notes at their original indices", () => {
    const doc = song();
    const { doc: got, inverse } = applyOps(doc, {
      op: NOTES_REMOVE,
      args: { clip_id: "clip-1", ids: ["n1", "n3"] },
    });
    expect(got.arrangement.clips[0].midi?.notes.map((n) => n.id)).toStrictEqual(
      ["n2"],
    );
    expect(inverse).toStrictEqual([
      {
        op: NOTES_ADD,
        args: {
          clip_id: "clip-1",
          notes: [
            { id: "n1", tick: 0, length_tick: 480, pitch: 60, velocity: 100 },
            { id: "n3", tick: 960, length_tick: 480, pitch: 67, velocity: 80 },
          ],
          at: [0, 2],
        },
      },
    ]);

    const { doc: restored } = applyOps(got, ...inverse);
    expect(
      restored.arrangement.clips[0].midi?.notes.map((n) => n.id),
    ).toStrictEqual(["n1", "n2", "n3"]);
    expect(restored).toStrictEqual(doc);
  });

  it("inserts notes at descending indices in ascending order", () => {
    // The `at` entries are given out of order deliberately: each recorded index
    // must still refer to the same slot once the earlier notes are back.
    const { doc: got } = applyOps(song(), {
      op: NOTES_ADD,
      args: {
        clip_id: "clip-1",
        notes: [
          { id: "b", tick: 0, length_tick: 480, pitch: 62, velocity: 90 },
          { id: "a", tick: 0, length_tick: 480, pitch: 61, velocity: 90 },
        ],
        at: [3, 1],
      },
    });
    expect(got.arrangement.clips[0].midi?.notes.map((n) => n.id)).toStrictEqual(
      ["n1", "a", "n2", "b", "n3"],
    );
  });

  it("inverts a canvas move on a node that already had a position", () => {
    const doc = song();
    doc.canvas.nodes = { "syn-1": { x: 10, y: 20, w: 180 } };
    const { doc: got, inverse } = applyOps(doc, {
      op: CANVAS_NODE_MOVE,
      args: { id: "syn-1", x: 120, y: 64 },
    });
    // The unrelated width survives the move.
    expect(got.canvas.nodes["syn-1"]).toStrictEqual({ x: 120, y: 64, w: 180 });
    expect(inverse).toStrictEqual([
      { op: CANVAS_NODE_MOVE, args: { id: "syn-1", x: 10, y: 20 } },
    ]);
    const { doc: restored } = applyOps(got, ...inverse);
    expect(restored).toStrictEqual(doc);
  });

  it("drops a field set back to its zero value, as the wire format does", () => {
    // Go tags `muted` omitempty, so a clip that is not muted carries no key at
    // all. Leaving `muted: false` behind would make an otherwise-correct undo
    // produce a document that no longer equals the one before the edit.
    const { doc: muted } = applyOps(song(), {
      op: CLIP_UPDATE,
      args: { id: "clip-1", muted: true },
    });
    expect(muted.arrangement.clips[0]).toHaveProperty("muted", true);

    const { doc: unmuted } = applyOps(muted, {
      op: CLIP_UPDATE,
      args: { id: "clip-1", muted: false },
    });
    expect("muted" in unmuted.arrangement.clips[0]).toBe(false);
  });

  it("removes the parameter object when its last key is deleted", () => {
    const doc = song();
    doc.graph.nodes[1].params = { cutoff: 1200 };
    const { doc: got } = applyOps(doc, {
      op: GRAPH_NODE_SET_PARAMS,
      args: { id: "syn-1", params: { cutoff: null } },
    });
    expect("params" in got.graph.nodes[1]).toBe(false);
  });

  it("inverts a batch as one batch whose operations run in reverse", () => {
    const doc = song();
    const { doc: got, inverse } = applyOps(doc, {
      op: OPS_BATCH,
      args: {
        label: "Humanize",
        ops: [
          { op: PROJECT_RENAME, args: { name: "First" } },
          { op: PROJECT_RENAME, args: { name: "Second" } },
        ],
      },
    });
    expect(got.name).toBe("Second");
    expect(inverse).toStrictEqual([
      {
        op: OPS_BATCH,
        args: {
          ops: [
            { op: PROJECT_RENAME, args: { name: "First" } },
            { op: PROJECT_RENAME, args: { name: "Fixture" } },
          ],
          label: "Humanize",
        },
      },
    ]);
    const { doc: restored } = applyOps(got, ...inverse);
    expect(restored).toStrictEqual(doc);
  });

  it("rejects a result the validator would refuse", () => {
    expect(() =>
      applyOps(song(), {
        op: CLIP_UPDATE,
        args: { id: "clip-1", length_tick: 0 },
      }),
    ).toThrow(/length_tick must be positive/);
  });
});

describe("cloneProject", () => {
  it("preserves the difference between an absent, null and empty list", () => {
    const doc = song() as StudioProject & { assets: unknown };
    doc.assets = null;
    delete (doc.meta as { tags?: string[] }).tags;
    const copy = cloneProject(doc) as StudioProject & { assets: unknown };

    expect(copy.assets).toBeNull();
    expect(copy.arrangement.markers).toStrictEqual([]);
    expect("tags" in copy.meta).toBe(false);
  });

  it("does not alias the nested collections it copies", () => {
    const doc = song();
    const copy = cloneProject(doc);
    copy.arrangement.clips[0].midi?.notes.push({
      id: "x",
      tick: 0,
      length_tick: 1,
      pitch: 1,
      velocity: 1,
    });
    copy.graph.nodes[1].params!.cutoff = 1;
    expect(doc.arrangement.clips[0].midi?.notes).toHaveLength(3);
    expect(doc.graph.nodes[1].params).toStrictEqual({
      cutoff: 1200,
      resonance: 0.3,
    });
  });
});

describe("validateProject", () => {
  it("accepts the fixture document", () => {
    expect(validateProject(song())).toBeNull();
  });

  it("rejects a note pitch outside the MIDI range", () => {
    const doc = song();
    doc.arrangement.clips[0].midi!.notes[0].pitch = 200;
    expect(validateProject(doc)).toContain("pitch must be 0..127");
  });

  it("rejects a canvas entry for a node that does not exist", () => {
    const doc = song();
    doc.canvas.nodes = { "ghost-1": { x: 0, y: 0 } };
    expect(validateProject(doc)).toContain("canvas references unknown node");
  });
});
