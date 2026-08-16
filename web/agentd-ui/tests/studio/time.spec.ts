import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

import {
  MeterMap,
  TempoMap,
  formatPosition,
  gridTicks,
  humanize,
  parsePosition,
  quantize,
  snapTick,
  snapTickDown,
  type Position,
  type TempoEvent,
  type TimeSignature,
} from "@/lib/studio/time";

/**
 * These fixtures are executed by this suite *and* by the Go suite in
 * `internal/studio/timing/fixtures_test.go`. They are the contract that keeps
 * the two implementations from drifting; see
 * `internal/studio/timing/testdata/README.md`.
 *
 * Vitest runs from `web/agentd-ui`, so the fixtures live two levels up.
 */
const FIXTURE_DIR = path.resolve(
  process.cwd(),
  "../../internal/studio/timing/testdata",
);

function loadFixture<T>(name: string): T {
  const file = path.join(FIXTURE_DIR, name);
  let raw: string;
  try {
    raw = readFileSync(file, "utf8");
  } catch (err) {
    // Fail loudly: a conformance suite that silently finds no fixtures reports
    // green while proving nothing.
    throw new Error(
      `shared timing fixture ${name} could not be read from ${file}: ${String(err)}`,
    );
  }
  return JSON.parse(raw) as T;
}

interface TempoFixture {
  cases: Array<{
    name: string;
    tempo_map: TempoEvent[];
    points: Array<{ tick: number; seconds: number }>;
  }>;
}

interface MeterFixture {
  cases: Array<{
    name: string;
    signatures: TimeSignature[];
    points: Array<{
      tick: number;
      bar: number;
      beat: number;
      tick_in_beat: number;
      formatted: string;
    }>;
  }>;
}

interface QuantizeFixture {
  grid: Array<{
    name: string;
    division: number;
    triplet: boolean;
    dotted: boolean;
    ticks: number;
  }>;
  cases: Array<{
    name: string;
    tick: number;
    grid: number;
    strength: number;
    swing: number;
    want: number;
  }>;
}

describe("shared timing fixtures: tempo", () => {
  const fixture = loadFixture<TempoFixture>("tempo.json");

  it("has cases", () => {
    expect(fixture.cases.length).toBeGreaterThan(0);
  });

  for (const tc of fixture.cases) {
    it(tc.name, () => {
      expect(tc.points.length).toBeGreaterThan(0);
      const m = new TempoMap(tc.tempo_map);
      for (const point of tc.points) {
        expect(
          Math.abs(m.secondsAt(point.tick) - point.seconds),
          `secondsAt(${point.tick})`,
        ).toBeLessThanOrEqual(1e-9);
        expect(
          Math.abs(m.tickAt(point.seconds) - point.tick),
          `tickAt(${point.seconds}) round trip`,
        ).toBeLessThanOrEqual(1e-6);
      }
    });
  }
});

describe("shared timing fixtures: meter", () => {
  const fixture = loadFixture<MeterFixture>("meter.json");

  it("has cases", () => {
    expect(fixture.cases.length).toBeGreaterThan(0);
  });

  for (const tc of fixture.cases) {
    it(tc.name, () => {
      expect(tc.points.length).toBeGreaterThan(0);
      const m = new MeterMap(tc.signatures);
      for (const point of tc.points) {
        const got = m.positionAt(point.tick);
        expect(got.bar, `bar at tick ${point.tick}`).toBe(point.bar);
        expect(got.beat, `beat at tick ${point.tick}`).toBe(point.beat);
        expect(got.tick, `tick-in-beat at tick ${point.tick}`).toBe(
          point.tick_in_beat,
        );
        expect(formatPosition(got)).toBe(point.formatted);

        // Round trip: the position must map back to the same tick.
        expect(m.tickAtPosition(got)).toBe(point.tick);

        // And the formatted form must parse back to the same position.
        expect(parsePosition(point.formatted)).toEqual(got);
      }
    });
  }
});

describe("shared timing fixtures: quantize", () => {
  const fixture = loadFixture<QuantizeFixture>("quantize.json");

  it("has grid and quantize cases", () => {
    expect(fixture.grid.length).toBeGreaterThan(0);
    expect(fixture.cases.length).toBeGreaterThan(0);
  });

  for (const g of fixture.grid) {
    it(`grid/${g.name}`, () => {
      expect(gridTicks(g.division, g.triplet, g.dotted)).toBe(g.ticks);
    });
  }

  for (const tc of fixture.cases) {
    it(tc.name, () => {
      expect(quantize(tc.tick, tc.grid, tc.strength, tc.swing)).toBe(tc.want);
    });
  }
});

describe("Go-to-TS porting hazards", () => {
  it("floors negative ticks in snapTickDown rather than truncating", () => {
    // Go's `/` truncates toward zero; the explicit decrement makes the result
    // floor. A naive TS port using bare `/` would return -0 / 480 / 960 here.
    expect(snapTickDown(-1, 480)).toBe(-480);
    expect(snapTickDown(-479, 480)).toBe(-480);
    expect(snapTickDown(-480, 480)).toBe(-480);
    expect(snapTickDown(-481, 480)).toBe(-960);
    expect(snapTickDown(0, 480)).toBe(0);
    expect(snapTickDown(479, 480)).toBe(0);
    expect(snapTickDown(480, 480)).toBe(480);
    expect(snapTickDown(123, 0)).toBe(123);
  });

  it("rounds negative halves away from zero like Go's math.Round", () => {
    // -240/480 is exactly -0.5. Math.round(-0.5) is -0 (toward +Infinity);
    // Go's math.Round(-0.5) is -1, so the grid line is -480.
    expect(snapTick(-240, 480)).toBe(-480);
    expect(snapTick(240, 480)).toBe(480);
    expect(snapTick(-720, 480)).toBe(-960);

    // The same rounding runs on the strength blend inside quantize: moving
    // tick -5 half-way to grid line 0 gives exactly -2.5, which must land on
    // -3, not -2.
    expect(quantize(-5, 480, 0.5, 0)).toBe(-3);

    // ...and on humanize's offset: rng() == 0.25 maps to -0.5 of the amount.
    expect(humanize(() => 0.25, 1)).toBe(-1);
    expect(humanize(() => 0.75, 1)).toBe(1);
    expect(humanize(() => 0.5, 0)).toBe(0);
  });

  it("keeps integer division exact for triplet and dotted grids", () => {
    expect(gridTicks(0, false, false)).toBe(960);
    expect(gridTicks(-4, false, false)).toBe(960);
    // 240 * 2 / 3 == 160 exactly; a float port would yield 159.999... styles.
    expect(gridTicks(16, true, false)).toBe(160);
    expect(gridTicks(16, false, true)).toBe(360);
    expect(Number.isInteger(gridTicks(32, true, true))).toBe(true);
    // PPQ*4/division floors below one tick, and the floor guard returns 1.
    expect(gridTicks(8192, false, false)).toBe(1);
  });
});

describe("time model basics", () => {
  it("defaults an empty tempo map to 120 BPM instead of dividing by zero", () => {
    const m = new TempoMap([]);
    expect(m.events()).toEqual([{ tick: 0, bpm: 120, curve: "step" }]);
    expect(m.bpmAt(0)).toBe(120);
    expect(m.secondsAt(960)).toBeCloseTo(0.5, 12);
  });

  it("sorts and repairs tempo events on construction", () => {
    const m = new TempoMap([
      { tick: 3840, bpm: 240, curve: "bogus" as TempoEvent["curve"] },
      { tick: 0, bpm: 120, curve: "step" },
      { tick: 1920, bpm: 0, curve: "step" },
    ]);
    expect(m.events()).toEqual([
      { tick: 0, bpm: 120, curve: "step" },
      { tick: 3840, bpm: 240, curve: "step" },
    ]);
  });

  it("does not let callers mutate a constructed tempo map", () => {
    const input: TempoEvent[] = [{ tick: 0, bpm: 120, curve: "step" }];
    const m = new TempoMap(input);
    input[0].bpm = 240;
    m.events()[0].bpm = 300;
    expect(m.bpmAt(0)).toBe(120);
  });

  it("interpolates BPM through a linear ramp", () => {
    const m = new TempoMap([
      { tick: 0, bpm: 60, curve: "step" },
      { tick: 960, bpm: 180, curve: "linear" },
    ]);
    expect(m.bpmAt(0)).toBe(60);
    expect(m.bpmAt(480)).toBe(120);
    expect(m.bpmAt(960)).toBe(180);
    expect(m.bpmAt(2000)).toBe(180);
  });

  it("converts ticks to samples and back", () => {
    const m = new TempoMap([{ tick: 0, bpm: 120, curve: "step" }]);
    expect(m.samplesAt(960, 48000)).toBe(24000);
    expect(m.tickAtSample(24000, 48000)).toBeCloseTo(960, 6);
  });

  it("inserts a 4/4 signature when the first bar is missing", () => {
    const m = new MeterMap([{ bar: 3, numerator: 3, denominator: 4 }]);
    expect(m.signatures()).toEqual([
      { bar: 1, numerator: 4, denominator: 4 },
      { bar: 3, numerator: 3, denominator: 4 },
    ]);
    expect(m.barStartTick(3)).toBe(3840 * 2);
    expect(m.signatureAt(3840 * 2).numerator).toBe(3);
  });

  it("clamps negative ticks and sub-1 bars", () => {
    const m = new MeterMap([]);
    expect(m.positionAt(-1)).toEqual({ bar: 1, beat: 1, tick: 0 });
    expect(m.tickAtPosition({ bar: 0, beat: 1, tick: 0 })).toBe(0);
  });

  it("parses partial positions and rejects malformed ones", () => {
    expect(parsePosition("5")).toEqual({ bar: 5, beat: 1, tick: 0 });
    expect(parsePosition(" 5.2 ")).toEqual({ bar: 5, beat: 2, tick: 0 });
    expect(parsePosition("5.2.240")).toEqual({ bar: 5, beat: 2, tick: 240 });
    expect(() => parsePosition("")).toThrow();
    expect(() => parsePosition("0.1.0")).toThrow();
    expect(() => parsePosition("1.0.0")).toThrow();
    expect(() => parsePosition("1.1.-1")).toThrow();
    expect(() => parsePosition("1.1.1.1")).toThrow();
    expect(() => parsePosition("a.1.1")).toThrow();
    expect(() => parsePosition("1.5.1")).not.toThrow();
  });

  it("formats a position with a zero-padded tick", () => {
    const p: Position = { bar: 12, beat: 3, tick: 7 };
    expect(formatPosition(p)).toBe("12.3.007");
    expect(parsePosition(formatPosition(p))).toEqual(p);
  });

  it("returns the tick unchanged for a non-positive grid", () => {
    expect(snapTick(123, 0)).toBe(123);
    expect(quantize(123, 0, 1, 0)).toBe(123);
  });

  it("clamps strength and swing to their documented ranges", () => {
    expect(quantize(500, 480, 5, 0)).toBe(quantize(500, 480, 1, 0));
    expect(quantize(500, 480, -5, 0)).toBe(quantize(500, 480, 0, 0));
    expect(quantize(480, 480, 1, 9)).toBe(quantize(480, 480, 1, 1));
  });
});
