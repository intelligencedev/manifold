import { compilePlaylist } from "../core/playlist";
import { EngineRunner } from "../worklet/runner";
import type { FromWorklet } from "../worklet/protocol";
import { TempoMap } from "@/lib/studio/time";
import type { StudioDocument } from "@/types/studio";

/**
 * Offline rendering — the same engine, driven faster than realtime.
 *
 * The load-bearing decision here is that this runs an `EngineRunner`, the exact
 * class the worklet runs, rather than a render loop written for export. A
 * separate offline path is the classic way a DAW ends up with a mix that does
 * not match what was heard: the two implementations drift, usually somewhere
 * boring like event ordering or a filter's initial state, and the difference
 * only shows up after someone has already shipped the render.
 *
 * Sharing the runner makes the realtime-versus-offline test in
 * `tests/studio/offline.spec.ts` almost tautological, which is the goal. The
 * test's real job is to fail the day someone speeds this up by bypassing the
 * sequencer or rendering the whole range as one enormous block.
 */

export interface OfflineProgress {
  /** Frames rendered so far. */
  frames: number;
  /** Frames expected in total, tail included. */
  totalFrames: number;
  /** 0..1. */
  fraction: number;
}

export interface OfflineRenderOptions {
  sampleRate?: number;
  /**
   * Frames per block. Defaults to the realtime block size so a render is
   * bit-identical to playback rather than merely equivalent.
   */
  blockSize?: number;
  startTick?: number;
  endTick?: number;
  /**
   * Seconds rendered past `endTick` so reverb and release tails are not
   * truncated. Cutting a tail dead is one of the most recognisable signs of a
   * render that was treated as a pure sample-count problem.
   */
  tailSeconds?: number;
  /** Called every `progressInterval` blocks. */
  onProgress?: (progress: OfflineProgress) => void;
  /** Blocks between progress callbacks. */
  progressInterval?: number;
  /** Polled alongside progress; returning true ends the render early. */
  shouldCancel?: () => boolean;
}

export interface OfflineRenderResult {
  /** Planar, one Float32Array per channel. */
  channels: Float32Array[];
  sampleRate: number;
  frames: number;
  /** Node types in the document this build could not construct. */
  unknownTypes: string[];
  /** True when `shouldCancel` ended the render; `channels` holds the partial. */
  cancelled: boolean;
  /** Errors the engine reported. Non-empty means the audio is suspect. */
  errors: string[];
}

/** Matches the worklet's block size, so playback and render agree sample for sample. */
export const OFFLINE_BLOCK_SIZE = 128;

const CHANNEL_COUNT = 2;

/**
 * Renders a tick range to planar float audio.
 *
 * Synchronous by design: a Worker is what keeps this off the UI thread, and
 * making the core async would force every test to await while buying nothing —
 * there is no I/O here to overlap with. `renderWorker.ts` is the thin wrapper
 * that gives it a thread.
 */
export function renderOffline(
  doc: StudioDocument,
  options: OfflineRenderOptions = {},
): OfflineRenderResult {
  const sampleRate = options.sampleRate ?? 48000;
  const blockSize = options.blockSize ?? OFFLINE_BLOCK_SIZE;
  const startTick = options.startTick ?? 0;
  const endTick = options.endTick ?? documentEndTick(doc);
  const tailSeconds = options.tailSeconds ?? 0;
  const progressInterval = Math.max(1, options.progressInterval ?? 64);

  const errors: string[] = [];
  const post = (message: FromWorklet) => {
    if (message.type === "error") errors.push(message.message);
    if (message.type === "loaded") unknownTypes = message.unknownTypes;
  };
  let unknownTypes: string[] = [];

  // A counting clock rather than Date.now(): the runner uses it only for load
  // statistics, but wall-clock time is the one input that would make an
  // otherwise deterministic render depend on how busy the machine was.
  let fakeClock = 0;
  const runner = new EngineRunner(
    sampleRate,
    blockSize,
    post,
    () => fakeClock++,
  );

  runner.handle({ type: "load", doc });
  // Meter reports cost work and produce messages nobody reads offline. Pushing
  // the interval past the render silences them without a special case in the
  // runner.
  runner.handle({ type: "meter-interval", ms: Number.MAX_SAFE_INTEGER });
  runner.handle({ type: "transport", action: "seek", tick: startTick });
  runner.handle({ type: "transport", action: "play" });

  const totalFrames = plannedFrames(
    doc,
    startTick,
    endTick,
    tailSeconds,
    sampleRate,
  );
  const totalBlocks = Math.ceil(totalFrames / blockSize);

  const channels = Array.from(
    { length: CHANNEL_COUNT },
    () => new Float32Array(totalBlocks * blockSize),
  );
  const scratch = Array.from(
    { length: CHANNEL_COUNT },
    () => new Float32Array(blockSize),
  );

  let cancelled = false;
  let rendered = 0;

  for (let block = 0; block < totalBlocks; block++) {
    runner.render(scratch);
    for (let c = 0; c < CHANNEL_COUNT; c++) {
      channels[c].set(scratch[c], rendered);
    }
    rendered += blockSize;

    if ((block + 1) % progressInterval === 0 || block + 1 === totalBlocks) {
      options.onProgress?.({
        frames: Math.min(rendered, totalFrames),
        totalFrames,
        fraction: totalFrames > 0 ? Math.min(1, rendered / totalFrames) : 1,
      });
      if (options.shouldCancel?.()) {
        cancelled = true;
        break;
      }
    }
  }

  // Trimmed to the requested length: the buffer is block-aligned, and handing
  // back the padding would append up to a block of audio the caller did not ask
  // for. Cancellation trims to what was actually rendered instead.
  const frames = cancelled ? rendered : Math.min(rendered, totalFrames);

  return {
    channels: channels.map((channel) => channel.slice(0, frames)),
    sampleRate,
    frames,
    unknownTypes,
    cancelled,
    errors,
  };
}

/**
 * Frames needed to cover the range.
 *
 * Ticks are converted through the document's tempo map rather than a single
 * BPM, so a render of a song with tempo changes is the right length. Getting
 * this from the first tempo event alone would silently truncate anything that
 * slows down.
 */
function plannedFrames(
  doc: StudioDocument,
  startTick: number,
  endTick: number,
  tailSeconds: number,
  sampleRate: number,
): number {
  const tempo = new TempoMap(
    (doc.tempo_map ?? []).map((event) => ({
      tick: event.tick,
      bpm: event.bpm,
      curve: event.curve,
    })),
  );
  const span = Math.max(
    0,
    tempo.secondsAt(Math.max(startTick, endTick)) - tempo.secondsAt(startTick),
  );
  return Math.ceil((span + Math.max(0, tailSeconds)) * sampleRate);
}

/**
 * Where the song ends, when the caller does not say.
 *
 * Taken from the compiled playlist rather than by walking clips here: the
 * playlist already resolves loops, trims and offsets, so a clip whose content
 * repeats four times ends where it is actually heard to end. Re-deriving it
 * from `start_tick + length_tick` would be a second answer to the same
 * question, and the two would disagree the first time either changed.
 *
 * A song with nothing scheduled still renders a bar rather than zero frames,
 * because an export that produces an empty file reads as a bug even when it is
 * technically correct.
 */
export function documentEndTick(doc: StudioDocument): number {
  const end = compilePlaylist(doc).endTick;
  return end > 0 ? end : 3840;
}
