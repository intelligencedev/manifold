import type { StudioProject } from "@/types/studio";

/**
 * The message protocol between the main thread and the audio worklet.
 *
 * Everything crossing this boundary must survive structured cloning, which is
 * why the main thread sends the *document* rather than a compiled program: a
 * program holds live node instances, and those cannot be cloned. The worklet
 * builds its own program from the document using the same builder, so both
 * sides run identical code and the graph cannot drift between them.
 */

/** Main thread to worklet. */
export type ToWorklet =
  | {
      type: "load";
      /** The document to build a program from. */
      doc: StudioProject;
      /** Seed for anything random, so a render reproduces. */
      seed?: number;
    }
  | { type: "param"; nodeId: string; param: string; value: number }
  | { type: "playlist"; doc: StudioProject }
  | { type: "transport"; action: "play" | "stop" | "seek"; tick?: number }
  | { type: "loop"; startTick: number; endTick: number; enabled: boolean }
  | { type: "tempo"; bpm: number }
  | {
      type: "solo";
      /**
       * Channel node ids that must be silent.
       *
       * The resolved answer, not the solo flags. Whether a channel is silenced
       * depends on every *other* track's solo state, which is a question about
       * the document rather than about any node — so the main thread works it
       * out and the worklet is told the result.
       */
      silent: string[];
    }
  | { type: "meter-interval"; ms: number }
  | { type: "reset" };

/** Worklet to main thread. */
export type FromWorklet =
  | {
      type: "loaded";
      /** Node types in the document this build does not know. */
      unknownTypes: string[];
      /** Compensation delay through the graph, in samples. */
      latency: number;
      nodeCount: number;
      /** Which kernel the worklet resolved, so a silent scalar fallback shows. */
      kernel?: string;
    }
  | { type: "error"; message: string }
  | {
      type: "meters";
      /** Peak and RMS per metered node, keyed by node id. */
      values: Record<string, { peak: number[]; rms: number[] }>;
      /** Transport position at the moment of measurement. */
      tick: number;
      playing: boolean;
    }
  | {
      type: "stats";
      /** Fraction of the block budget used, averaged over the report window. */
      load: number;
      /** Blocks that overran their budget since the last report. */
      overruns: number;
    };

/**
 * How often the worklet reports meters and load.
 *
 * 30 Hz rather than per block: a block is 2.7 ms, so per-block reporting would
 * post 375 messages a second per stream and spend more time serialising than
 * rendering. The eye cannot resolve faster than this anyway, and peak meters
 * hold their maximum between reports so nothing is missed.
 *
 * On desktop this is the only path, because WebKit does not grant
 * SharedArrayBuffer to the custom-scheme origin Wails serves from — measured in
 * Phase 0, see docs/studio.md.
 */
export const DEFAULT_METER_INTERVAL_MS = 33;

/**
 * The name the processor registers under.
 *
 * Defined here because both sides need it and they are built separately: the
 * worklet by vite.worklet.config.ts, the host by the main build. Two string
 * literals drifted apart once already, which fails at runtime with "processor
 * not registered" and nothing to point at the cause.
 */
export const STUDIO_PROCESSOR_NAME = "studio-engine";
