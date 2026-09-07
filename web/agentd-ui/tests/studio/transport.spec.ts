import { describe, expect, it } from "vitest";

import { EventQueue } from "@/lib/studio/engine/core/events";
import { compilePlaylist } from "@/lib/studio/engine/core/playlist";
import { Sequencer } from "@/lib/studio/engine/core/sequencer";
import { Transport } from "@/lib/studio/engine/core/transport";
import { MeterMap, TempoMap } from "@/lib/studio/time";
import type { StudioProject } from "@/types/studio";

const SR = 48000;
const PPQ = 960;

function transport(options: Partial<Parameters<typeof makeTransport>[0]> = {}) {
  return makeTransport({ bpm: 120, ...options });
}

function makeTransport(options: {
  bpm: number;
  loop?: { startTick: number; endTick: number; enabled: boolean };
  countInBars?: number;
  numerator?: number;
  denominator?: number;
}) {
  return new Transport({
    sampleRate: SR,
    tempo: new TempoMap([{ tick: 0, bpm: options.bpm, curve: "step" }]),
    meter: new MeterMap([
      {
        bar: 1,
        numerator: options.numerator ?? 4,
        denominator: options.denominator ?? 4,
      },
    ]),
    loop: options.loop,
    countInBars: options.countInBars,
  });
}

describe("transport", () => {
  it("does not advance while stopped, but still yields a segment", () => {
    const t = transport();
    // Nodes keep rendering when stopped: a reverb tail must not be cut off by
    // pressing stop.
    const segments = t.advance(128);
    expect(segments).toHaveLength(1);
    expect(segments[0].frames).toBe(128);
    expect(segments[0].startTick).toBe(segments[0].endTick);
    expect(t.tick).toBe(0);
  });

  it("advances at the rate the tempo map dictates", () => {
    const t = transport({ bpm: 120 });
    t.play();

    // At 120 BPM a quarter note is 0.5 s = 24000 frames, so 24000 frames is
    // exactly one beat, or 960 ticks.
    t.advance(24000);
    expect(t.tick).toBeCloseTo(PPQ, 3);
  });

  it("reports position as bar, beat and tick", () => {
    const t = transport();
    t.seek(PPQ * 4); // one bar of 4/4
    expect(t.position()).toEqual({ bar: 2, beat: 1, tick: 0 });
  });

  it("clamps a seek before the song start", () => {
    const t = transport();
    t.seek(-5000);
    expect(t.tick).toBe(0);
  });

  // The case that makes segments necessary: one block covering two disjoint
  // regions of the song.
  it("splits a block that crosses the loop end", () => {
    const t = transport({
      loop: { startTick: 0, endTick: PPQ, enabled: true },
    });
    t.play();
    // One beat is 24000 frames; render 32000 so the block crosses the end.
    const segments = t.advance(32000);

    expect(segments).toHaveLength(2);
    expect(segments[0].frames).toBe(24000);
    expect(segments[0].endTick).toBeCloseTo(PPQ, 3);
    expect(segments[0].wrapped).toBe(false);

    expect(segments[1].frameOffset).toBe(24000);
    expect(segments[1].frames).toBe(8000);
    expect(segments[1].startTick).toBe(0);
    expect(segments[1].wrapped).toBe(true);

    // Frames are conserved: a gap or an overlap would be a click.
    expect(segments[0].frames + segments[1].frames).toBe(32000);
  });

  it("does not split when the loop is disabled", () => {
    const t = transport({
      loop: { startTick: 0, endTick: PPQ, enabled: false },
    });
    t.play();
    expect(t.advance(32000)).toHaveLength(1);
  });

  // A loop shorter than a block would spin forever without a bound.
  it("survives a loop shorter than one block", () => {
    const t = transport({
      loop: { startTick: 0, endTick: 10, enabled: true },
    });
    t.play();
    const segments = t.advance(4096);
    expect(segments.length).toBeGreaterThan(1);
    expect(segments.length).toBeLessThanOrEqual(64);
    const total = segments.reduce((sum, s) => sum + s.frames, 0);
    expect(total).toBe(4096);
  });

  it("wraps repeatedly without drifting", () => {
    const t = transport({
      loop: { startTick: 0, endTick: PPQ * 4, enabled: true },
    });
    t.play();

    // Two bars of blocks over a one-bar loop; the playhead must stay inside it.
    for (let i = 0; i < 800; i++) t.advance(128);
    expect(t.tick).toBeGreaterThanOrEqual(0);
    expect(t.tick).toBeLessThanOrEqual(PPQ * 4);
  });

  it("lists the beats inside a range, marking downbeats", () => {
    const t = transport();
    const beats = t.beatsIn(0, PPQ * 4);

    expect(beats.map((b) => b.tick)).toEqual([0, 960, 1920, 2880]);
    expect(beats.map((b) => b.downbeat)).toEqual([true, false, false, false]);
  });

  it("follows the meter when listing beats", () => {
    // In 6/8 the beat is an eighth note, so a bar has six of them.
    const t = makeTransport({ bpm: 120, numerator: 6, denominator: 8 });
    const beats = t.beatsIn(0, PPQ * 3);
    expect(beats).toHaveLength(6);
    expect(beats[0].downbeat).toBe(true);
    expect(beats[1].downbeat).toBe(false);
  });

  // A count-in that held the playhead still would make a recording land a bar
  // late.
  it("rewinds by the count-in length and counts down", () => {
    const t = makeTransport({ bpm: 120, countInBars: 2 });
    t.seek(PPQ * 4 * 4); // bar 5
    t.startWithCountIn();

    expect(t.isPlaying).toBe(true);
    expect(t.isCountingIn).toBe(true);
    expect(t.position().bar).toBe(3);
  });

  it("plays immediately when no count-in is configured", () => {
    const t = makeTransport({ bpm: 120, countInBars: 0 });
    t.seek(PPQ * 4);
    t.startWithCountIn();
    expect(t.isCountingIn).toBe(false);
    expect(t.tick).toBe(PPQ * 4);
  });

  it("maps a tick inside a segment to a sample offset", () => {
    const t = transport();
    t.play();
    const [segment] = t.advance(48000);

    // Half a beat in is 12000 frames at 120 BPM.
    expect(t.frameForTick(segment, PPQ / 2)).toBe(12000);
  });
});

// --- playlist ---------------------------------------------------------------

function song(clips: StudioProject["arrangement"]["clips"]): StudioProject {
  return {
    schema: 1,
    id: "s",
    name: "s",
    manifold_project_id: "",
    settings: {
      sample_rate: SR,
      ppq: PPQ,
      key: { root: 0, scale: "major" },
      loop: { start_tick: 0, end_tick: 0, enabled: false },
    },
    tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
    time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
    tracks: [
      {
        id: "t1",
        name: "Lead",
        kind: "instrument",
        nodes: { input: "in", instrument: "syn", channel: "ch" },
      },
    ],
    graph: { nodes: [], edges: [] },
    arrangement: { clips, markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: {} },
    meta: { version: 1 },
  };
}

function midiClip(
  over: Partial<StudioProject["arrangement"]["clips"][0]> = {},
) {
  return {
    id: "c1",
    track_id: "t1",
    kind: "midi" as const,
    start_tick: 0,
    length_tick: PPQ * 4,
    midi: {
      notes: [
        { id: "n1", tick: 0, length_tick: PPQ, pitch: 60, velocity: 100 },
        { id: "n2", tick: PPQ, length_tick: PPQ, pitch: 64, velocity: 90 },
      ],
    },
    ...over,
  };
}

describe("playlist", () => {
  it("offsets clip notes onto the timeline", () => {
    const playlist = compilePlaylist(song([midiClip({ start_tick: PPQ * 8 })]));
    expect(playlist.notes.map((n) => n.startTick)).toEqual([PPQ * 8, PPQ * 9]);
    expect(playlist.notes[0].targetNodeId).toBe("syn");
  });

  it("trims a note that would sound past the clip's end", () => {
    const playlist = compilePlaylist(
      song([
        midiClip({
          length_tick: PPQ,
          midi: {
            notes: [
              {
                id: "n",
                tick: 0,
                length_tick: PPQ * 4,
                pitch: 60,
                velocity: 100,
              },
            ],
          },
        }),
      ]),
    );
    // Without trimming, shortening a clip would leave its notes sounding past
    // the edge the user just dragged.
    expect(playlist.notes[0].endTick).toBe(PPQ);
  });

  it("skips into the content when a clip is trimmed from the left", () => {
    const playlist = compilePlaylist(song([midiClip({ offset_tick: PPQ })]));
    // The first note is now before the clip's content start and is gone; the
    // second lands at the clip start.
    expect(playlist.notes).toHaveLength(1);
    expect(playlist.notes[0].pitch).toBe(64);
    expect(playlist.notes[0].startTick).toBe(0);
  });

  it("repeats a looped clip's content", () => {
    const playlist = compilePlaylist(
      song([
        midiClip({
          length_tick: PPQ * 4,
          loop: { length_tick: PPQ * 2, enabled: true },
        }),
      ]),
    );
    // A two-beat phrase in a four-beat clip sounds twice.
    expect(playlist.notes.map((n) => n.startTick)).toEqual([
      0,
      PPQ,
      PPQ * 2,
      PPQ * 3,
    ]);
  });

  it("drops muted clips rather than silencing them downstream", () => {
    expect(
      compilePlaylist(song([midiClip({ muted: true })])).notes,
    ).toHaveLength(0);
  });

  it("drops a clip on a track with no instrument", () => {
    const doc = song([midiClip()]);
    doc.tracks[0].nodes = { input: "in", channel: "ch" };
    // The arrangement still shows the clip; adding an instrument makes it play.
    expect(compilePlaylist(doc).notes).toHaveLength(0);
  });

  it("orders notes deterministically", () => {
    const doc = song([
      midiClip({
        midi: {
          notes: [
            { id: "b", tick: 0, length_tick: PPQ, pitch: 67, velocity: 90 },
            { id: "a", tick: 0, length_tick: PPQ, pitch: 60, velocity: 90 },
          ],
        },
      }),
    ]);
    // Two notes on one tick must always be delivered in the same order, or a
    // voice allocator under pressure steals differently and goldens diverge.
    const first = compilePlaylist(doc).notes.map((n) => n.pitch);
    for (let i = 0; i < 10; i++) {
      expect(compilePlaylist(doc).notes.map((n) => n.pitch)).toEqual(first);
    }
    expect(first).toEqual([60, 67]);
  });

  it("bounds repeats for a pathologically short loop", () => {
    const playlist = compilePlaylist(
      song([
        midiClip({
          length_tick: PPQ * 1000,
          loop: { length_tick: 1, enabled: true },
        }),
      ]),
    );
    expect(playlist.notes.length).toBeGreaterThan(0);
    expect(playlist.notes.length).toBeLessThan(20000);
  });
});

// --- sequencer --------------------------------------------------------------

describe("sequencer", () => {
  function harness() {
    const queues = new Map<string, EventQueue>();
    const queueFor = (id: string) => {
      let queue = queues.get(id);
      if (!queue) {
        queue = new EventQueue();
        queues.set(id, queue);
      }
      return queue;
    };
    return { queues, queueFor };
  }

  it("emits a note-on at the right sample offset", () => {
    const t = transport();
    t.play();
    const sequencer = new Sequencer();
    sequencer.setPlaylist(compilePlaylist(song([midiClip()])));

    const { queues, queueFor } = harness();
    sequencer.render(t, t.advance(48000), queueFor);

    const events = queues.get("syn")?.midi ?? [];
    expect(events[0].kind).toBe("note_on");
    expect(events[0].frame).toBe(0);
    expect(events[0].a).toBe(60);
    // The second note is a beat in: 24000 frames at 120 BPM.
    expect(events.find((e) => e.a === 64)?.frame).toBe(24000);
  });

  it("emits a note-off when a note ends", () => {
    const t = transport();
    t.play();
    const sequencer = new Sequencer();
    sequencer.setPlaylist(compilePlaylist(song([midiClip()])));

    const { queues, queueFor } = harness();
    sequencer.render(t, t.advance(48000), queueFor);

    const offs = (queues.get("syn")?.midi ?? []).filter(
      (e) => e.kind === "note_off",
    );
    expect(offs.length).toBeGreaterThan(0);
  });

  // The classic stuck note, and the reason a DAW has a panic button.
  it("stops sounding notes when a loop wraps", () => {
    const t = transport({
      loop: { startTick: 0, endTick: PPQ * 2, enabled: true },
    });
    t.play();

    const sequencer = new Sequencer();
    sequencer.setPlaylist(
      compilePlaylist(
        song([
          midiClip({
            midi: {
              notes: [
                // Extends past the loop end on purpose.
                {
                  id: "n",
                  tick: 0,
                  length_tick: PPQ * 4,
                  pitch: 60,
                  velocity: 100,
                },
              ],
            },
          }),
        ]),
      ),
    );

    const { queues, queueFor } = harness();
    // One beat, then enough to cross the two-beat loop end.
    sequencer.render(t, t.advance(24000), queueFor);
    expect(sequencer.soundingCount()).toBe(1);

    sequencer.render(t, t.advance(48000), queueFor);

    const events = queues.get("syn")?.midi ?? [];
    expect(events.some((e) => e.kind === "note_off")).toBe(true);
    expect(sequencer.soundingCount()).toBeLessThanOrEqual(1);
  });

  it("stops everything on demand", () => {
    const t = transport();
    t.play();
    const sequencer = new Sequencer();
    sequencer.setPlaylist(compilePlaylist(song([midiClip()])));

    const { queues, queueFor } = harness();
    sequencer.render(t, t.advance(1000), queueFor);
    expect(sequencer.soundingCount()).toBe(1);

    sequencer.allNotesOff(queueFor);
    expect(sequencer.soundingCount()).toBe(0);
    expect(
      (queues.get("syn")?.midi ?? []).filter((e) => e.kind === "note_off"),
    ).toHaveLength(1);
  });

  // Regression: processing all note-offs before all note-ons skipped the off
  // for a note that both started and ended inside one block, because it was not
  // yet sounding when the offs were handled. Events are emitted in timeline
  // order instead.
  it("emits both events for a note contained in one block", () => {
    const t = transport();
    t.play();
    const sequencer = new Sequencer();
    sequencer.setPlaylist(
      compilePlaylist(
        song([
          midiClip({
            midi: {
              notes: [
                {
                  id: "n",
                  tick: 0,
                  length_tick: 240,
                  pitch: 60,
                  velocity: 100,
                },
              ],
            },
          }),
        ]),
      ),
    );

    const { queues, queueFor } = harness();
    // One beat: comfortably longer than the note.
    sequencer.render(t, t.advance(24000), queueFor);

    const events = queues.get("syn")?.midi ?? [];
    expect(events.map((e) => e.kind)).toEqual(["note_on", "note_off"]);
    expect(events[0].frame).toBeLessThan(events[1].frame);
    expect(sequencer.soundingCount()).toBe(0);
  });

  // Retriggering the same pitch must stop the old voice before starting the
  // new one, or the allocator holds two voices for one key.
  it("orders note-off before note-on at the same position", () => {
    const t = transport();
    t.play();
    const sequencer = new Sequencer();
    sequencer.setPlaylist(
      compilePlaylist(
        song([
          midiClip({
            midi: {
              notes: [
                {
                  id: "a",
                  tick: 0,
                  length_tick: 480,
                  pitch: 60,
                  velocity: 100,
                },
                {
                  id: "b",
                  tick: 480,
                  length_tick: 480,
                  pitch: 60,
                  velocity: 100,
                },
              ],
            },
          }),
        ]),
      ),
    );

    const { queues, queueFor } = harness();
    sequencer.render(t, t.advance(48000), queueFor);

    const kinds = (queues.get("syn")?.midi ?? []).map((e) => e.kind);
    expect(kinds).toEqual(["note_on", "note_off", "note_on", "note_off"]);
  });

  it("schedules nothing while stopped", () => {
    const t = transport();
    const sequencer = new Sequencer();
    sequencer.setPlaylist(compilePlaylist(song([midiClip()])));

    const { queues, queueFor } = harness();
    sequencer.render(t, t.advance(48000), queueFor);
    expect(queues.get("syn")?.midi ?? []).toHaveLength(0);
  });
});
