import { readFileSync } from "node:fs";
import path from "node:path";

import { describe, expect, it } from "vitest";

import {
  STUDIO_PPQ,
  STUDIO_SCHEMA_FIELDS,
  STUDIO_SCHEMA_VERSION,
  type StudioProject,
} from "@/types/studio";

// The generated schema lives outside src/, so it is read from disk rather than
// imported. Vitest runs from web/agentd-ui.
const SCHEMA_PATH = path.resolve(
  process.cwd(),
  "../../docs/studio/schema/project.v1.json",
);

interface JSONSchemaObject {
  properties?: Record<string, unknown>;
  required?: string[];
  $defs?: Record<string, JSONSchemaObject>;
}

const schema = JSON.parse(
  readFileSync(SCHEMA_PATH, "utf8"),
) as JSONSchemaObject;

describe("studio document types", () => {
  it("mirrors the Go constants", () => {
    expect(STUDIO_SCHEMA_VERSION).toBe(1);
    expect(STUDIO_PPQ).toBe(960);
  });

  // Compile-time conformance: if these literals typecheck, the shapes match.
  it("accepts a fully populated document", () => {
    const full: StudioProject = {
      schema: STUDIO_SCHEMA_VERSION,
      id: "song-1",
      name: "Full",
      manifold_project_id: "proj-1",
      settings: {
        sample_rate: 48000,
        ppq: STUDIO_PPQ,
        key: { root: 0, scale: "major" },
        loop: { start_tick: 0, end_tick: 3840, enabled: true },
      },
      tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
      time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
      tracks: [
        {
          id: "t1",
          name: "Keys",
          color: "#8899ff",
          kind: "instrument",
          parent_id: "folder1",
          nodes: { input: "n_in", instrument: "n_inst", channel: "n_ch" },
          height: 96,
          collapsed: false,
          armed: true,
          monitor: "auto",
          input: { device_id: "dev0", channels: [0, 1] },
        },
      ],
      graph: {
        nodes: [
          {
            id: "n_in",
            type: "io.track_in",
            title: "In",
            track_id: "t1",
            params: { gain: 1 },
            bypass: false,
            state: { zones: [] },
            realm: "rt",
          },
        ],
        edges: [
          {
            id: "e1",
            from: { node: "n_in", port: "out" },
            to: { node: "n_ch", port: "in" },
            amount: 0.5,
          },
        ],
      },
      arrangement: {
        clips: [
          {
            id: "c1",
            track_id: "t1",
            kind: "midi",
            start_tick: 0,
            length_tick: 1920,
            offset_tick: 0,
            loop: { length_tick: 960, enabled: true },
            name: "Riff",
            color: "#334455",
            muted: false,
            gain_db: -3,
            fade_in: 10,
            fade_out: 20,
            midi: {
              notes: [
                {
                  id: "n1",
                  tick: 0,
                  length_tick: 480,
                  pitch: 60,
                  velocity: 100,
                  release_velocity: 64,
                  channel: 1,
                  probability: 0.75,
                },
              ],
              cc: [{ controller: 1, points: [{ tick: 0, value: 64 }] }],
            },
          },
          {
            id: "c2",
            track_id: "t1",
            kind: "audio",
            start_tick: 1920,
            length_tick: 1920,
            audio: {
              asset_id: "a1",
              stretch: "repitch",
              rate: 1.5,
              reverse: true,
            },
          },
        ],
        markers: [{ id: "m1", tick: 0, name: "Top" }],
        sections: [
          {
            id: "s1",
            start_tick: 0,
            length_tick: 3840,
            name: "Verse",
            color: "#112233",
          },
        ],
        automation: [
          {
            id: "al1",
            track_id: "t1",
            node_id: "n_in",
            param: "gain",
            points: [{ tick: 0, value: 0.5, curve: "linear" }],
          },
        ],
      },
      assets: [
        {
          id: "a1",
          sha256: "abc",
          kind: "audio",
          mime: "audio/wav",
          name: "kick.wav",
          bytes: 1024,
          duration_ms: 500,
          sample_rate: 48000,
          channels: 2,
          provenance: { provider: "test" },
        },
      ],
      canvas: {
        nodes: { n_in: { x: 0, y: 0, w: 160, h: 80, collapsed: false } },
      },
      meta: { version: 1, tags: ["demo"] },
    };

    expect(full.tracks[0]?.nodes.instrument).toBe("n_inst");
    expect(full.arrangement.clips).toHaveLength(2);
  });

  it("accepts a minimal document with only required fields", () => {
    const minimal: StudioProject = {
      schema: STUDIO_SCHEMA_VERSION,
      id: "song-2",
      name: "Minimal",
      manifold_project_id: "proj-1",
      settings: {
        sample_rate: 48000,
        ppq: STUDIO_PPQ,
        key: { root: 0, scale: "major" },
        loop: { start_tick: 0, end_tick: 0, enabled: false },
      },
      tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
      time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
      tracks: [],
      graph: { nodes: [], edges: [] },
      arrangement: { clips: [], markers: [], sections: [], automation: [] },
      assets: [],
      canvas: { nodes: {} },
      meta: { version: 1 },
    };

    expect(minimal.meta.version).toBe(1);
    expect(minimal.assets).toHaveLength(0);
  });
});

describe("studio schema drift guard", () => {
  const defs = schema.$defs ?? {};

  it("reads the generated schema", () => {
    expect(Object.keys(defs).length).toBeGreaterThan(20);
    expect(schema.properties).toBeDefined();
  });

  it("covers the root document properties", () => {
    const expected = Object.keys(schema.properties ?? {}).sort();
    expect([...STUDIO_SCHEMA_FIELDS.Project].sort()).toEqual(expected);
  });

  it("has a TypeScript mirror for every $defs entry", () => {
    expect(
      Object.keys(defs).filter((name) => !(name in STUDIO_SCHEMA_FIELDS)),
    ).toEqual([]);
  });

  it("mirrors every property of every $defs entry", () => {
    const mismatches: Record<
      string,
      { schema: string[]; typescript: string[] }
    > = {};

    for (const [name, def] of Object.entries(defs)) {
      const fromSchema = Object.keys(def.properties ?? {}).sort();
      const fromTypes = [...(STUDIO_SCHEMA_FIELDS[name] ?? [])].sort();
      if (JSON.stringify(fromSchema) !== JSON.stringify(fromTypes)) {
        mismatches[name] = { schema: fromSchema, typescript: fromTypes };
      }
    }

    expect(mismatches).toEqual({});
  });

  it("declares no TypeScript-only types", () => {
    const known = new Set([...Object.keys(defs), "Project"]);
    expect(
      Object.keys(STUDIO_SCHEMA_FIELDS).filter((name) => !known.has(name)),
    ).toEqual([]);
  });
});
