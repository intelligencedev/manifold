import { MeterMap, TempoMap, type Position } from "@/lib/studio/time";

/**
 * One contiguous stretch of timeline covered by part of a block.
 *
 * A block normally maps to a single stretch. It maps to several when the
 * playhead crosses a loop boundary mid-block, because the block then covers two
 * disjoint regions of the song — the end of the loop and its beginning. Every
 * consumer works in segments so that a note at the top of a loop lands on the
 * right sample rather than being deferred to the next block.
 */
export interface TransportSegment {
  /** Offset of this segment within the block, in samples. */
  frameOffset: number;
  /** Length of this segment, in samples. */
  frames: number;
  /** Timeline position at the first sample, in ticks. */
  startTick: number;
  /** Timeline position just past the last sample, in ticks. */
  endTick: number;
  /** True when this segment begins immediately after a loop wrap. */
  wrapped: boolean;
}

export interface LoopRegion {
  startTick: number;
  endTick: number;
  enabled: boolean;
}

export interface TransportOptions {
  sampleRate: number;
  tempo: TempoMap;
  meter?: MeterMap;
  loop?: LoopRegion;
  /** Bars of count-in before recording. Zero disables it. */
  countInBars?: number;
}

/**
 * The playhead.
 *
 * Position is held in ticks rather than samples because the tempo map is the
 * authority on how the two relate, and a tempo change must move the playhead in
 * musical time, not real time. Advancing converts through seconds, so a tempo
 * ramp is integrated exactly rather than approximated per block.
 */
export class Transport {
  private sampleRate: number;
  private tempo: TempoMap;
  private meter: MeterMap;
  private loopRegion: LoopRegion;
  private countInBars: number;

  private positionTick = 0;
  private playing = false;
  /** Bars of count-in remaining, counted down as the playhead advances. */
  private countInRemaining = 0;

  constructor(options: TransportOptions) {
    this.sampleRate = options.sampleRate;
    this.tempo = options.tempo;
    this.meter = options.meter ?? new MeterMap([]);
    this.loopRegion = options.loop ?? {
      startTick: 0,
      endTick: 0,
      enabled: false,
    };
    this.countInBars = options.countInBars ?? 0;
  }

  get tick(): number {
    return this.positionTick;
  }

  get isPlaying(): boolean {
    return this.playing;
  }

  get isCountingIn(): boolean {
    return this.countInRemaining > 0;
  }

  position(): Position {
    return this.meter.positionAt(Math.round(this.positionTick));
  }

  seconds(): number {
    return this.tempo.secondsAt(Math.round(this.positionTick));
  }

  setTempo(tempo: TempoMap): void {
    this.tempo = tempo;
  }

  setMeter(meter: MeterMap): void {
    this.meter = meter;
  }

  setLoop(loop: LoopRegion): void {
    this.loopRegion = loop;
  }

  setSampleRate(rate: number): void {
    this.sampleRate = rate;
  }

  play(): void {
    this.playing = true;
  }

  stop(): void {
    this.playing = false;
  }

  /** Moves the playhead. Negative positions are clamped to the song start. */
  seek(tick: number): void {
    this.positionTick = Math.max(0, tick);
  }

  /**
   * Starts playback preceded by a count-in.
   *
   * The playhead is moved back by the count-in length rather than held still,
   * so the metronome counts in over real timeline positions and a recording
   * that starts early lands where the musician expects.
   */
  startWithCountIn(): void {
    if (this.countInBars <= 0) {
      this.play();
      return;
    }
    const current = this.meter.positionAt(Math.round(this.positionTick));
    const startBar = Math.max(1, current.bar - this.countInBars);
    this.countInRemaining = this.countInBars;
    this.positionTick = this.meter.barStartTick(startBar);
    this.playing = true;
  }

  /**
   * Advances by one block and returns the timeline stretches it covers.
   *
   * A stopped transport still returns one segment, of zero musical length, so
   * callers do not need a separate path for it: nodes keep rendering (a reverb
   * tail must not be cut off by pressing stop) while nothing new is scheduled.
   */
  advance(blockSize: number): TransportSegment[] {
    if (!this.playing) {
      return [
        {
          frameOffset: 0,
          frames: blockSize,
          startTick: this.positionTick,
          endTick: this.positionTick,
          wrapped: false,
        },
      ];
    }

    const segments: TransportSegment[] = [];
    let framesLeft = blockSize;
    let offset = 0;
    let wrapped = false;

    // A loop shorter than a block would otherwise spin here forever.
    const maxSegments = 64;

    while (framesLeft > 0 && segments.length < maxSegments) {
      const startTick = this.positionTick;
      const startSeconds = this.tempo.secondsAt(Math.round(startTick));
      const endSeconds = startSeconds + framesLeft / this.sampleRate;
      const endTick = this.tempo.tickAt(endSeconds);

      const loop = this.loopRegion;
      const looping =
        loop.enabled &&
        loop.endTick > loop.startTick &&
        startTick < loop.endTick &&
        endTick > loop.endTick;

      if (!looping) {
        segments.push({
          frameOffset: offset,
          frames: framesLeft,
          startTick,
          endTick,
          wrapped,
        });
        this.positionTick = endTick;
        break;
      }

      // Split at the loop end. Rounding to whole samples keeps the playhead on
      // sample boundaries; the residue is absorbed by recomputing the position
      // from the loop start rather than accumulating drift across wraps.
      const loopEndSeconds = this.tempo.secondsAt(loop.endTick);
      let framesToEnd = Math.round(
        (loopEndSeconds - startSeconds) * this.sampleRate,
      );
      framesToEnd = Math.max(0, Math.min(framesToEnd, framesLeft));

      if (framesToEnd > 0) {
        segments.push({
          frameOffset: offset,
          frames: framesToEnd,
          startTick,
          endTick: loop.endTick,
          wrapped,
        });
      }

      offset += framesToEnd;
      framesLeft -= framesToEnd;
      this.positionTick = loop.startTick;
      wrapped = true;

      // A zero-length step would not consume frames and would spin; treat it as
      // the loop being unusably short and stop splitting.
      if (framesToEnd === 0) {
        segments.push({
          frameOffset: offset,
          frames: framesLeft,
          startTick: loop.startTick,
          endTick: loop.startTick,
          wrapped: true,
        });
        break;
      }
    }

    // Count-in is measured in bars elapsed, so it survives tempo changes.
    if (this.countInRemaining > 0 && segments.length > 0) {
      const last = segments[segments.length - 1];
      const bar = this.meter.positionAt(Math.round(last.endTick)).bar;
      const startBar = this.meter.positionAt(
        Math.round(segments[0].startTick),
      ).bar;
      if (bar > startBar) {
        this.countInRemaining = Math.max(
          0,
          this.countInRemaining - (bar - startBar),
        );
      }
    }

    return segments;
  }

  /**
   * The beat positions inside a tick range, for the metronome.
   *
   * Returns absolute ticks so the caller can convert each to a sample offset
   * within its segment. The first beat of a bar is reported separately because
   * a metronome accents the downbeat, which is what makes a count-in legible.
   */
  beatsIn(
    startTick: number,
    endTick: number,
  ): { tick: number; downbeat: boolean }[] {
    if (endTick <= startTick) return [];

    const out: { tick: number; downbeat: boolean }[] = [];
    const startPosition = this.meter.positionAt(Math.floor(startTick));

    // Walk beat by beat from the beat containing startTick. Meters change, so
    // beat length cannot be assumed constant across the range.
    let bar = startPosition.bar;
    let beat = startPosition.beat;

    // A beat exactly on startTick counts; one before it does not.
    let tick = this.meter.tickAtPosition({ bar, beat, tick: 0 });
    if (tick < startTick) {
      ({ bar, beat } = this.nextBeat(bar, beat));
      tick = this.meter.tickAtPosition({ bar, beat, tick: 0 });
    }

    // Bounded so a malformed meter cannot spin.
    for (let guard = 0; guard < 4096 && tick < endTick; guard++) {
      out.push({ tick, downbeat: beat === 1 });
      ({ bar, beat } = this.nextBeat(bar, beat));
      tick = this.meter.tickAtPosition({ bar, beat, tick: 0 });
    }
    return out;
  }

  private nextBeat(bar: number, beat: number): { bar: number; beat: number } {
    const signature = this.meter.signatureAt(
      this.meter.tickAtPosition({ bar, beat, tick: 0 }),
    );
    if (beat >= signature.numerator) return { bar: bar + 1, beat: 1 };
    return { bar, beat: beat + 1 };
  }

  /** Converts a tick inside a segment to a sample offset within the block. */
  frameForTick(segment: TransportSegment, tick: number): number {
    if (segment.endTick <= segment.startTick) return segment.frameOffset;
    const startSeconds = this.tempo.secondsAt(Math.round(segment.startTick));
    const tickSeconds = this.tempo.secondsAt(Math.round(tick));
    const frame = Math.round((tickSeconds - startSeconds) * this.sampleRate);
    return (
      segment.frameOffset + Math.max(0, Math.min(frame, segment.frames - 1))
    );
  }
}
