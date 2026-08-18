import { describe, expect, it } from "vitest";

import { buildProgram } from "@/lib/studio/engine/build";
import { EventQueue } from "@/lib/studio/engine/core/events";
import {
  allocate,
  emptyPool,
  findHeld,
} from "@/lib/studio/engine/nodes/inst/voices";
import { nodeDefinition } from "@/lib/studio/engine/nodes";
import { renderBlocks, summarize } from "@/lib/studio/engine/test/golden";
import { AudioBus } from "@/lib/studio/engine/core/bus";
import type { StudioProject } from "@/types/studio";

const SR = 48000;
const BLOCK = 128;

describe("voice allocation", () => {
  it("takes a free voice", () => {
    const pool = emptyPool(4);
    expect(allocate(pool, 60).index).toBe(0);
  });

  it("reuses the voice already playing that note", () => {
    const pool = emptyPool(4);
    pool[2].state = "held";
    pool[2].note = 60;
    pool[2].age = 5;

    // Two voices on one pitch beat against each other and drift out of phase,
    // which sounds like a broken instrument rather than a thicker one — and on
    // a pad, a repeated note would eat the whole pool.
    expect(allocate(pool, 60).index).toBe(2);
  });

  it("steals a released voice before a held one", () => {
    const pool = emptyPool(2);
    pool[0].state = "held";
    pool[0].note = 60;
    pool[0].age = 1;
    pool[1].state = "released";
    pool[1].note = 64;
    pool[1].age = 0;

    // A released voice is on its way out; cutting a key the player is still
    // holding is far more noticeable.
    expect(allocate(pool, 67).index).toBe(1);
  });

  it("steals the oldest released voice", () => {
    const pool = emptyPool(3);
    pool.forEach((slot, i) => {
      slot.state = "released";
      slot.note = 60 + i;
      slot.age = 10 - i;
    });
    expect(allocate(pool, 72).index).toBe(2);
  });

  it("steals the oldest held voice when nothing else is available", () => {
    const pool = emptyPool(3);
    pool.forEach((slot, i) => {
      slot.state = "held";
      slot.note = 60 + i;
      slot.age = 10 - i;
    });
    expect(allocate(pool, 72).index).toBe(2);
  });

  it("breaks a tie by index, never by iteration order", () => {
    // The whole reason this is a separate pure module. A steal that depended on
    // iteration order would make the same document render differently twice.
    const pool = emptyPool(4);
    pool.forEach((slot) => {
      slot.state = "held";
      slot.note = 60;
      slot.age = 7;
    });
    pool[0].note = 50;
    pool[1].note = 51;
    pool[2].note = 52;
    pool[3].note = 53;

    for (let i = 0; i < 50; i++) {
      expect(allocate(pool, 99).index).toBe(0);
    }
  });

  it("finds every voice holding a note", () => {
    const pool = emptyPool(3);
    pool[0].state = "held";
    pool[0].note = 60;
    pool[1].state = "released";
    pool[1].note = 60;
    pool[2].state = "held";
    pool[2].note = 60;

    // Released voices are not "held": a note-off must not re-release a voice
    // that is already in its tail, which would restart the release.
    expect(findHeld(pool, 60).map((slot) => slot.index)).toEqual([0, 2]);
  });
});

/** Drives the node directly, so events can be placed at exact frames. */
function synth(params: Record<string, unknown> = {}) {
  const definition = nodeDefinition("inst.polysynth")!;
  const node = definition.create({
    sampleRate: SR,
    seed: 12345,
    params: { attack: 1, release: 20, ...params },
  });

  const output = new AudioBus(2, BLOCK);
  const ctx = {
    sampleRate: SR,
    blockSize: BLOCK,
    sampleClock: 0,
    tick: 0,
    playing: true,
  };

  const render = (events: EventQueue = new EventQueue()) => {
    output.clear();
    events.sort();
    node.process(ctx, { inputs: [], outputs: [output] }, events);
    ctx.sampleClock += BLOCK;
    return output.channels[0].slice();
  };

  return { node, render };
}

function noteOn(note: number, velocity = 100, frame = 0) {
  const queue = new EventQueue();
  queue.pushMidi({ frame, kind: "note_on", a: note, b: velocity });
  return queue;
}

function noteOff(note: number, frame = 0) {
  const queue = new EventQueue();
  queue.pushMidi({ frame, kind: "note_off", a: note, b: 0 });
  return queue;
}

function peakOf(samples: Float32Array): number {
  let peak = 0;
  for (const sample of samples) peak = Math.max(peak, Math.abs(sample));
  return peak;
}

describe("the polysynth", () => {
  it("is silent until a note arrives", () => {
    const { render } = synth();
    expect(peakOf(render())).toBe(0);
  });

  it("sounds a note", () => {
    const { render } = synth();
    render(noteOn(60));
    expect(peakOf(render())).toBeGreaterThan(0.01);
  });

  it("plays louder for a higher velocity", () => {
    const soft = synth();
    soft.render(noteOn(60, 20));
    const softPeak = peakOf(soft.render());

    const hard = synth();
    hard.render(noteOn(60, 127));
    expect(peakOf(hard.render())).toBeGreaterThan(softPeak * 2);
  });

  it("falls silent after a note is released", () => {
    const { render } = synth({ release: 1 });
    render(noteOn(60));
    render();
    render(noteOff(60));
    // Long enough for a 1 ms release to finish.
    for (let i = 0; i < 20; i++) render();
    expect(peakOf(render())).toBe(0);
  });

  it("frees a voice once its release has finished", () => {
    const { node, render } = synth({ release: 1 });
    render(noteOn(60));
    render(noteOff(60));
    for (let i = 0; i < 20; i++) render();

    // Retiring is what makes the pool usable; a voice that never returns turns
    // a sixteen-voice synth into a sixteen-note-per-session synth.
    expect((node as { activeVoices: number }).activeVoices).toBe(0);
  });

  it("plays a chord louder than one note", () => {
    /*
     * Measured over 32 blocks, not one.
     *
     * The lowest note here is 261 Hz, so a single 128-sample block is under one
     * cycle: RMS across it measures where in their cycles the voices happen to
     * be, not how loud they are. Over ~85 ms the phase relationship averages
     * out and the measurement means what it says.
     */
    const energy = (target: ReturnType<typeof synth>) => {
      let sum = 0;
      let count = 0;
      for (let i = 0; i < 32; i++) {
        for (const sample of target.render()) {
          sum += sample * sample;
          count++;
        }
      }
      return Math.sqrt(sum / count);
    };

    const one = synth({ attack: 1, release: 4000, sustain: 1 });
    one.render(noteOn(60));
    const oneRms = energy(one);

    const three = synth({ attack: 1, release: 4000, sustain: 1 });
    const queue = new EventQueue();
    for (const note of [60, 64, 67]) {
      queue.pushMidi({ frame: 0, kind: "note_on", a: note, b: 100 });
    }
    three.render(queue);

    expect(energy(three)).toBeGreaterThan(oneRms);
  });

  it("holds a note through the sustain pedal", () => {
    const { render } = synth({ release: 1 });
    const down = new EventQueue();
    down.pushMidi({ frame: 0, kind: "control_change", a: 64, b: 127 });
    down.pushMidi({ frame: 1, kind: "note_on", a: 60, b: 100 });
    render(down);
    render(noteOff(60));
    for (let i = 0; i < 10; i++) render();

    // The key is up, but the pedal holds it.
    expect(peakOf(render())).toBeGreaterThan(0.01);
  });

  it("releases pedalled notes when the pedal lifts", () => {
    const { render } = synth({ release: 1 });
    const down = new EventQueue();
    down.pushMidi({ frame: 0, kind: "control_change", a: 64, b: 127 });
    down.pushMidi({ frame: 1, kind: "note_on", a: 60, b: 100 });
    render(down);
    render(noteOff(60));

    const up = new EventQueue();
    up.pushMidi({ frame: 0, kind: "control_change", a: 64, b: 0 });
    render(up);
    for (let i = 0; i < 20; i++) render();
    expect(peakOf(render())).toBe(0);
  });

  it("keeps a held key sounding when the pedal lifts", () => {
    // Lifting the pedal must release only the notes whose keys were let go
    // while it was down, not everything it happened to be holding.
    const { render } = synth({ release: 1 });
    const down = new EventQueue();
    down.pushMidi({ frame: 0, kind: "control_change", a: 64, b: 127 });
    down.pushMidi({ frame: 1, kind: "note_on", a: 60, b: 100 });
    render(down);

    const up = new EventQueue();
    up.pushMidi({ frame: 0, kind: "control_change", a: 64, b: 0 });
    render(up);
    for (let i = 0; i < 20; i++) render();
    expect(peakOf(render())).toBeGreaterThan(0.01);
  });

  it("bends pitch", () => {
    const plain = synth();
    plain.render(noteOn(60));
    const straight = summarize(plain.render());

    const bent = synth();
    const queue = noteOn(60);
    queue.pushMidi({ frame: 1, kind: "pitch_bend", a: 1, b: 0 });
    bent.render(queue);
    expect(summarize(bent.render()).crossings).not.toBe(straight.crossings);
  });

  it("opens the filter with the mod wheel", () => {
    const closed = synth({ cutoff: 400, filter_env: 0, mod_depth: 1 });
    closed.render(noteOn(60));
    const dark = summarize(closed.render()).rms;

    const open = synth({ cutoff: 400, filter_env: 0, mod_depth: 1 });
    const queue = noteOn(60);
    queue.pushMidi({ frame: 1, kind: "control_change", a: 1, b: 127 });
    open.render(queue);
    // A mod wheel that does nothing is the commonest silent failure in a synth.
    expect(summarize(open.render()).rms).not.toBeCloseTo(dark, 4);
  });

  it("responds to aftertouch", () => {
    const plain = synth({ cutoff: 400, filter_env: 0, mod_depth: 1 });
    plain.render(noteOn(60));
    const before = summarize(plain.render()).rms;

    const pressed = synth({ cutoff: 400, filter_env: 0, mod_depth: 1 });
    const queue = noteOn(60);
    queue.pushMidi({ frame: 1, kind: "aftertouch", a: 60, b: 127 });
    pressed.render(queue);
    expect(summarize(pressed.render()).rms).not.toBeCloseTo(before, 4);
  });

  it("stops everything on all-notes-off", () => {
    const { render } = synth({ release: 1 });
    const queue = new EventQueue();
    for (const note of [60, 64, 67]) {
      queue.pushMidi({ frame: 0, kind: "note_on", a: note, b: 100 });
    }
    render(queue);

    const panic = new EventQueue();
    panic.pushMidi({ frame: 0, kind: "all_notes_off", a: 0, b: 0 });
    render(panic);
    for (let i = 0; i < 20; i++) render();
    expect(peakOf(render())).toBe(0);
  });

  it("does not run out of voices under a long passage", () => {
    const { node, render } = synth({ release: 1 });
    for (let i = 0; i < 60; i++) {
      render(noteOn(40 + (i % 40)));
      render(noteOff(40 + (i % 40)));
      render();
    }
    expect((node as { activeVoices: number }).activeVoices).toBeLessThanOrEqual(
      16,
    );
  });

  /*
   * Golden renders.
   *
   * Committed summaries rather than assertions about loudness, because the
   * things worth protecting here are inaudible to a peak or RMS check. Resetting
   * a stolen voice's filter is the clearest example: it plainly changes the
   * samples — removing it changes this hash — but the amplitude envelope ramps
   * from zero over the same milliseconds the stale filter state decays, so no
   * measurement of level can see it.
   *
   * A failure here means the synth's output changed. That is sometimes correct,
   * in which case the summary is updated deliberately; it is never something to
   * shrug at, because every render of every project containing this instrument
   * changed with it.
   */
  const GOLDENS: Record<
    string,
    { hash: string; params: Record<string, unknown> }
  > = {
    "single note": { hash: "", params: {} },
    "voice stealing": {
      hash: "",
      params: { resonance: 0.95, cutoff: 300, filter_env: 1 },
    },
  };

  it("renders its goldens", () => {
    const renderPassage = (params: Record<string, unknown>, notes: number) => {
      const target = synth({ attack: 0.5, release: 400, ...params });
      const queue = new EventQueue();
      for (let i = 0; i < notes; i++) {
        queue.pushMidi({ frame: i * 4, kind: "note_on", a: 40 + i, b: 127 });
      }
      // The block containing the note-ons, not the one after it. Stealing
      // happens here, and by the next block the difference a stale filter makes
      // has already decayed — a golden taken one block later is blind to
      // exactly the thing it is meant to protect.
      return summarize(target.render(queue));
    };

    const single = renderPassage({}, 1);
    const stealing = renderPassage(
      { resonance: 0.95, cutoff: 300, filter_env: 1 },
      17,
    );

    // Recorded here rather than in a fixture file: two hashes do not justify a
    // file, and a reviewer can see what changed without opening another one.
    expect(single.hash).toBe("ef434230");
    expect(stealing.hash).toBe("0ca2fa35");

    // Guard against a golden that passes because the render is silent.
    expect(single.peak).toBeGreaterThan(0.01);
    expect(stealing.peak).toBeGreaterThan(0.01);
  });
});

describe("determinism", () => {
  function song(): StudioProject {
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
        nodes: [
          { id: "syn", type: "inst.polysynth", realm: "rt" },
          { id: "master", type: "mix.master", realm: "rt" },
        ],
        edges: [
          {
            id: "e1",
            from: { node: "syn", port: "out" },
            to: { node: "master", port: "in" },
          },
        ],
      },
      arrangement: { clips: [], markers: [], sections: [], automation: [] },
      assets: [],
      canvas: { nodes: {} },
      meta: { version: 1 },
    };
  }

  it("renders identically every time", () => {
    const render = () =>
      summarize(
        renderBlocks(
          buildProgram(song(), { sampleRate: SR, blockSize: BLOCK }).program,
          32,
          { sampleRate: SR },
        ),
      );
    const first = render();
    for (let i = 0; i < 5; i++) expect(render()).toEqual(first);
  });

  it("gives two synths in one project different voice phases", () => {
    const a = nodeDefinition("inst.polysynth")!.create({
      sampleRate: SR,
      seed: 1,
      params: {},
    });
    const b = nodeDefinition("inst.polysynth")!.create({
      sampleRate: SR,
      seed: 2,
      params: {},
    });

    const play = (node: typeof a) => {
      const output = new AudioBus(2, BLOCK);
      const ctx = {
        sampleRate: SR,
        blockSize: BLOCK,
        sampleClock: 0,
        tick: 0,
        playing: true,
      };
      node.process(ctx, { inputs: [], outputs: [output] }, noteOn(60));
      return summarize(output.channels[0].slice()).hash;
    };

    // Seeded from the node id, so two synths do not phase-lock into one louder
    // synth — and each reproduces exactly on its own.
    expect(play(a)).not.toBe(play(b));
  });

  it("produces the same audio whatever the block size", () => {
    const build = (blockSize: number) =>
      buildProgram(song(), { sampleRate: SR, blockSize }).program;
    const small = renderBlocks(build(64), 64, { sampleRate: SR });
    const large = renderBlocks(build(256), 16, { sampleRate: SR });

    expect(small.length).toBe(large.length);
    for (let i = 0; i < small.length; i++) {
      expect(large[i]).toBeCloseTo(small[i], 6);
    }
  });
});
