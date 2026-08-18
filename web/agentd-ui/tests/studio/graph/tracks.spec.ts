import { describe, expect, it } from "vitest";

import { compilePlaylist } from "@/lib/studio/engine/core/playlist";
import { renderOffline } from "@/lib/studio/engine/offline/OfflineRenderer";
import {
  addTrackOps,
  armTrackOps,
  findMaster,
  removeTrackOps,
  silentChannels,
  updateTrackOps,
} from "@/lib/studio/graph";
import { applyOps } from "@/lib/studio/model";
import type { StudioProject } from "@/types/studio";

const SR = 48000;

function doc(over: Partial<StudioProject> = {}): StudioProject {
  return {
    schema: 1,
    id: "s",
    name: "s",
    manifold_project_id: "",
    settings: {
      sample_rate: SR,
      ppq: 960,
      key: { root: 0, scale: "major" },
      loop: { start_tick: 0, end_tick: 0, enabled: false },
    },
    tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
    time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
    tracks: [],
    graph: {
      nodes: [{ id: "master", type: "mix.master", realm: "rt" }],
      edges: [],
    },
    arrangement: { clips: [], markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: { master: { x: 900, y: 0 } } },
    meta: { version: 1 },
    ...over,
  };
}

describe("adding a track", () => {
  it("produces a document the validator accepts", () => {
    const base = doc();
    const { ops } = addTrackOps(base, {
      name: "Lead",
      instrument: "gen.click",
    });

    // A track's spine must resolve in the graph or the document is invalid, so
    // anything less than the whole batch is refused and the button appears to
    // do nothing. applyOps validates, so this failing is that failing.
    const after = applyOps(base, ...ops).doc;
    expect(after.tracks).toHaveLength(1);
    expect(after.tracks[0].name).toBe("Lead");
  });

  it("creates the spine and names it", () => {
    const base = doc();
    const { ops, nodes } = addTrackOps(base, {
      name: "Lead",
      instrument: "gen.click",
    });
    const after = applyOps(base, ...ops).doc;
    const track = after.tracks[0];

    expect(track.nodes.input).toBe(nodes.input);
    expect(track.nodes.instrument).toBe(nodes.instrument);
    expect(track.nodes.channel).toBe(nodes.channel);
    // Every spine node resolves, which is what the validator requires.
    const ids = new Set(after.graph.nodes.map((node) => node.id));
    expect(ids.has(track.nodes.input)).toBe(true);
    expect(ids.has(track.nodes.channel)).toBe(true);
  });

  it("wires notes in and audio out", () => {
    const base = doc();
    const { ops, nodes } = addTrackOps(base, {
      name: "Lead",
      instrument: "gen.click",
    });
    const after = applyOps(base, ...ops).doc;
    const edge = (from: string, to: string) =>
      after.graph.edges.some((e) => e.from.node === from && e.to.node === to);

    expect(edge(nodes.input, nodes.instrument!)).toBe(true);
    expect(edge(nodes.instrument!, nodes.channel)).toBe(true);
    expect(edge(nodes.channel, "master")).toBe(true);
  });

  it("marks the spine as belonging to the track", () => {
    const base = doc();
    const { ops, trackId } = addTrackOps(base, {
      name: "Lead",
      instrument: "gen.click",
    });
    const after = applyOps(base, ...ops).doc;
    const owned = after.graph.nodes.filter((node) => node.track_id === trackId);
    // So the canvas groups them, and so deleting the track finds them.
    expect(owned).toHaveLength(3);
  });

  it("leaves the channel unconnected when there is no master", () => {
    const base = doc({
      graph: { nodes: [], edges: [] },
      canvas: { nodes: {} },
    });
    expect(findMaster(base)).toBeNull();

    const { ops, nodes } = addTrackOps(base, { name: "Lead" });
    const after = applyOps(base, ...ops).doc;
    // A track silently routed into whatever node happened to be first is worse
    // than one that is visibly not plugged in.
    expect(after.graph.edges.some((e) => e.from.node === nodes.channel)).toBe(
      false,
    );
  });

  it("makes an audio track when no instrument is asked for", () => {
    const base = doc();
    const { ops } = addTrackOps(base, { name: "Vocals" });
    const after = applyOps(base, ...ops).doc;
    expect(after.tracks[0].kind).toBe("audio");
    expect(after.tracks[0].nodes.instrument).toBeUndefined();
  });

  it("lays the spine out left to right", () => {
    const base = doc();
    const { ops, nodes } = addTrackOps(base, {
      name: "Lead",
      instrument: "gen.click",
      at: { x: 0, y: 0 },
    });
    const after = applyOps(base, ...ops).doc;
    const x = (id: string) => after.canvas.nodes[id].x;
    expect(x(nodes.input)).toBeLessThan(x(nodes.instrument!));
    expect(x(nodes.instrument!)).toBeLessThan(x(nodes.channel));
  });

  it("does not stack a second track on the first", () => {
    let base = doc();
    const first = addTrackOps(base, { name: "One", instrument: "gen.click" });
    base = applyOps(base, ...first.ops).doc;
    const second = addTrackOps(base, { name: "Two", instrument: "gen.click" });
    base = applyOps(base, ...second.ops).doc;

    expect(base.canvas.nodes[second.nodes.input].y).toBeGreaterThan(
      base.canvas.nodes[first.nodes.input].y,
    );
  });

  it("gives each track distinct ids", () => {
    let base = doc();
    const ids = new Set<string>();
    for (let i = 0; i < 8; i++) {
      const result = addTrackOps(base, { name: `T${i}` });
      base = applyOps(base, ...result.ops).doc;
      ids.add(result.trackId);
    }
    expect(ids.size).toBe(8);
  });
});

describe("a new track makes sound", () => {
  it("plays a note delivered to its input, through to the master", () => {
    // The point of the spine. Notes enter at the input node and have to reach
    // the instrument through an event edge; if that routing is wrong, the track
    // is silent and no structural test would say so.
    const base = doc();
    const { ops, trackId, nodes } = addTrackOps(base, {
      name: "Lead",
      instrument: "gen.click",
    });
    let after = applyOps(base, ...ops).doc;

    after = applyOps(after, {
      op: "clip.add",
      args: {
        clip: {
          id: "c1",
          track_id: trackId,
          kind: "midi",
          start_tick: 0,
          length_tick: 960,
          midi: {
            notes: [
              { id: "n1", tick: 0, length_tick: 480, pitch: 72, velocity: 100 },
            ],
          },
        },
      },
    }).doc;

    // Rendered through the offline renderer rather than `renderBlocks`, which
    // drives the Engine directly and so never runs the sequencer — no note
    // would ever be pushed and the test would fail for the wrong reason.
    const rendered = renderOffline(after, { sampleRate: SR, endTick: 960 });
    let peak = 0;
    for (const sample of rendered.channels[0]) {
      peak = Math.max(peak, Math.abs(sample));
    }

    expect(rendered.errors).toEqual([]);
    expect(peak).toBeGreaterThan(0.01);
    expect(nodes.instrument).toBeTruthy();
  });

  it("delivers notes to the track's input, not straight to the instrument", () => {
    // The input node is the point a MIDI effect can be inserted at. Sending
    // notes straight to the instrument sounds identical today — there are no
    // MIDI effects yet — and would mean a transposer on the track had nothing
    // to transpose, so the routing is asserted directly rather than through
    // whether a sound came out.
    const base = doc();
    const { ops, trackId, nodes } = addTrackOps(base, {
      name: "Lead",
      instrument: "gen.click",
    });
    let after = applyOps(base, ...ops).doc;
    after = applyOps(after, {
      op: "clip.add",
      args: {
        clip: {
          id: "c1",
          track_id: trackId,
          kind: "midi",
          start_tick: 0,
          length_tick: 960,
          midi: {
            notes: [
              { id: "n1", tick: 0, length_tick: 480, pitch: 72, velocity: 100 },
            ],
          },
        },
      },
    }).doc;

    const playlist = compilePlaylist(after);
    expect(playlist.notes[0].targetNodeId).toBe(nodes.input);
    expect(playlist.notes[0].targetNodeId).not.toBe(nodes.instrument);
  });

  it("carries a note through a chain within one block", () => {
    // Events are forwarded in topological order, so a chain delivers end to end
    // in one block. Forwarding during the render loop instead would move a note
    // one node per block — a growing delay that depends on how many effects
    // happen to be in the way.
    const base = doc();
    const { ops, trackId, nodes } = addTrackOps(base, {
      name: "Lead",
      instrument: "gen.click",
    });
    let after = applyOps(base, ...ops).doc;

    // A second pass-through between the input and the instrument.
    after = applyOps(
      after,
      {
        op: "graph.node.add",
        args: {
          node: {
            id: "relay",
            type: "io.track_in",
            realm: "rt",
            track_id: trackId,
          },
        },
      },
      { op: "graph.edge.remove", args: { id: after.graph.edges[0].id } },
      {
        op: "graph.edge.add",
        args: {
          edge: {
            id: "r1",
            from: { node: nodes.input, port: "out" },
            to: { node: "relay", port: "notes" },
          },
        },
      },
      {
        op: "graph.edge.add",
        args: {
          edge: {
            id: "r2",
            from: { node: "relay", port: "out" },
            to: { node: nodes.instrument!, port: "notes" },
          },
        },
      },
      {
        op: "clip.add",
        args: {
          clip: {
            id: "c1",
            track_id: trackId,
            kind: "midi",
            start_tick: 0,
            length_tick: 960,
            midi: {
              notes: [
                {
                  id: "n1",
                  tick: 0,
                  length_tick: 480,
                  pitch: 72,
                  velocity: 100,
                },
              ],
            },
          },
        },
      },
    ).doc;

    const rendered = renderOffline(after, { sampleRate: SR, endTick: 240 });
    let peak = 0;
    for (const sample of rendered.channels[0]) {
      peak = Math.max(peak, Math.abs(sample));
    }
    expect(peak).toBeGreaterThan(0.01);
  });
});

describe("removing a track", () => {
  it("takes its nodes with it", () => {
    const base = doc();
    const { ops, trackId } = addTrackOps(base, {
      name: "Lead",
      instrument: "gen.click",
    });
    const withTrack = applyOps(base, ...ops).doc;

    const after = applyOps(
      withTrack,
      ...removeTrackOps(withTrack, trackId),
    ).doc;

    expect(after.tracks).toEqual([]);
    // Orphaned channels would still sum into the master, so deleting a track
    // would make no audible difference.
    expect(after.graph.nodes.map((node) => node.id)).toEqual(["master"]);
    expect(after.graph.edges).toEqual([]);
    expect(Object.keys(after.canvas.nodes)).toEqual(["master"]);
  });

  it("leaves other tracks alone", () => {
    let base = doc();
    const first = addTrackOps(base, { name: "One", instrument: "gen.click" });
    base = applyOps(base, ...first.ops).doc;
    const second = addTrackOps(base, { name: "Two", instrument: "gen.click" });
    base = applyOps(base, ...second.ops).doc;

    const after = applyOps(base, ...removeTrackOps(base, first.trackId)).doc;
    expect(after.tracks).toHaveLength(1);
    expect(after.tracks[0].id).toBe(second.trackId);
    expect(
      after.graph.nodes.some((node) => node.id === second.nodes.channel),
    ).toBe(true);
  });

  it("does nothing for a track that is not there", () => {
    expect(removeTrackOps(doc(), "ghost")).toEqual([]);
  });
});

describe("track header state", () => {
  function twoTracks() {
    let base = doc();
    const first = addTrackOps(base, { name: "One", instrument: "gen.click" });
    base = applyOps(base, ...first.ops).doc;
    const second = addTrackOps(base, { name: "Two", instrument: "gen.click" });
    base = applyOps(base, ...second.ops).doc;
    return { base, first, second };
  }

  it("renames and recolours", () => {
    const { base, first } = twoTracks();
    const after = applyOps(
      base,
      ...updateTrackOps(base, first.trackId, { name: "Bass", color: "#f00" }),
    ).doc;
    expect(after.tracks[0]).toMatchObject({ name: "Bass", color: "#f00" });
  });

  it("arms one track and disarms the rest", () => {
    const { base, first, second } = twoTracks();
    let after = applyOps(base, ...armTrackOps(base, first.trackId)).doc;
    after = applyOps(after, ...armTrackOps(after, second.trackId)).doc;

    // The router has one target; leaving the older track armed in the document
    // and silent in practice is a disagreement the user cannot see.
    expect(after.tracks.filter((track) => track.armed)).toHaveLength(1);
    expect(after.tracks.find((track) => track.armed)!.id).toBe(second.trackId);
  });

  it("emits nothing when the armed track is already armed", () => {
    const { base, first } = twoTracks();
    const armed = applyOps(base, ...armTrackOps(base, first.trackId)).doc;
    expect(armTrackOps(armed, first.trackId)).toEqual([]);
  });

  it("disarms everything", () => {
    const { base, first } = twoTracks();
    const armed = applyOps(base, ...armTrackOps(base, first.trackId)).doc;
    const after = applyOps(armed, ...armTrackOps(armed, null)).doc;
    expect(after.tracks.some((track) => track.armed)).toBe(false);
  });
});

describe("solo", () => {
  function threeTracks() {
    let base = doc();
    const made = [];
    for (const name of ["One", "Two", "Three"]) {
      const result = addTrackOps(base, { name, instrument: "gen.click" });
      base = applyOps(base, ...result.ops).doc;
      made.push(result);
    }
    return { base, made };
  }

  it("silences nothing when no track is soloed", () => {
    const { base } = threeTracks();
    expect(silentChannels(base)).toEqual(new Set());
  });

  it("silences every channel but the soloed one", () => {
    const { base, made } = threeTracks();
    const after = applyOps(
      base,
      ...updateTrackOps(base, made[1].trackId, { solo: true }),
    ).doc;

    expect(silentChannels(after)).toEqual(
      new Set([made[0].nodes.channel, made[2].nodes.channel]),
    );
  });

  it("keeps every soloed track audible", () => {
    let { base } = threeTracks();
    const { made } = threeTracks();
    base = applyOps(
      base,
      ...updateTrackOps(base, base.tracks[0].id, { solo: true }),
    ).doc;
    base = applyOps(
      base,
      ...updateTrackOps(base, base.tracks[1].id, { solo: true }),
    ).doc;

    expect(silentChannels(base)).toEqual(
      new Set([base.tracks[2].nodes.channel]),
    );
    void made;
  });

  it("says nothing about mute", () => {
    // Mute is the channel node's own parameter, which the engine already reads.
    // Folding it in here would give the engine one answer for two independent
    // switches, so un-soloing would un-mute.
    const { base, made } = threeTracks();
    const muted = applyOps(base, {
      op: "graph.node.set_params",
      args: { id: made[0].nodes.channel, params: { mute: 1 } },
    }).doc;
    expect(silentChannels(muted)).toEqual(new Set());
  });
});
