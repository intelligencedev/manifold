import type { StudioProject } from "@/types/studio";

import {
  STUDIO_PROCESSOR_NAME,
  type FromWorklet,
  type ToWorklet,
} from "../worklet/protocol";

export type EngineStatus =
  | "idle"
  | "starting"
  | "running"
  | "suspended"
  | "unsupported"
  | "error";

export interface MeterReading {
  peak: number[];
  rms: number[];
}

export interface EngineHostEvents {
  onMeters?(
    values: Record<string, MeterReading>,
    tick: number,
    playing: boolean,
  ): void;
  onStats?(load: number, overruns: number): void;
  onError?(message: string): void;
  onLoaded?(unknownTypes: string[], latency: number): void;
  onStatus?(status: EngineStatus): void;
}

export interface EngineHostOptions extends EngineHostEvents {
  /** URL of the built worklet bundle, imported with `?url` by the caller. */
  workletUrl: string;
  /** Injected in tests. */
  createContext?: () => AudioContext;
}

/**
 * Owns the AudioContext and the worklet node.
 *
 * The lifecycle here exists because browsers refuse to start audio without a
 * user gesture: a context created on page load begins suspended, and a project
 * that appears to be playing while producing silence is worse than one that
 * says it needs a click. `start` is therefore called from a real interaction
 * and the status is surfaced rather than assumed.
 */
export class AudioEngineHost {
  private context: AudioContext | null = null;
  private node: AudioWorkletNode | null = null;
  private status: EngineStatus = "idle";

  /** Sent once the worklet exists, so callers need not wait before loading. */
  private queued: ToWorklet[] = [];

  constructor(private readonly options: EngineHostOptions) {}

  get currentStatus(): EngineStatus {
    return this.status;
  }

  get sampleRate(): number {
    return this.context?.sampleRate ?? 0;
  }

  /**
   * The output latency the device reports, in seconds.
   *
   * Needed for recording alignment. WebKit reports `baseLatency` but not
   * `outputLatency`, so the number here is a lower bound on desktop rather than
   * the full round trip — measuring the rest requires a loopback test, which
   * Phase 9 does.
   */
  get latencySeconds(): number {
    if (!this.context) return 0;
    const base = this.context.baseLatency ?? 0;
    const output =
      (this.context as { outputLatency?: number }).outputLatency ?? 0;
    return base + output;
  }

  /**
   * Creates the context and loads the worklet. Must be called from a user
   * gesture.
   */
  async start(): Promise<void> {
    if (this.status === "running" || this.status === "starting") return;
    this.setStatus("starting");

    try {
      const context =
        this.options.createContext?.() ??
        new (window.AudioContext ?? window.webkitAudioContext)();
      this.context = context;

      await context.audioWorklet.addModule(this.options.workletUrl);

      const node = new AudioWorkletNode(context, STUDIO_PROCESSOR_NAME, {
        numberOfInputs: 0,
        numberOfOutputs: 1,
        outputChannelCount: [2],
      });
      node.port.onmessage = (event: MessageEvent<FromWorklet>) =>
        this.receive(event.data);
      node.connect(context.destination);
      this.node = node;

      // A context created outside a gesture starts suspended; resuming inside
      // one is what actually unlocks audio.
      if (context.state === "suspended") await context.resume();

      for (const message of this.queued) node.port.postMessage(message);
      this.queued = [];

      this.setStatus(context.state === "running" ? "running" : "suspended");
    } catch (error) {
      this.setStatus("error");
      this.options.onError?.(
        error instanceof Error ? error.message : String(error),
      );
    }
  }

  /** Stops audio and releases the device. */
  async stop(): Promise<void> {
    this.queued = [];
    this.node?.disconnect();
    this.node = null;
    if (this.context) {
      await this.context.close().catch(() => {
        // A context already closed by a device change is not an error worth
        // surfacing; the goal was to release it and it is released.
      });
    }
    this.context = null;
    this.setStatus("idle");
  }

  /**
   * Sends the document for the worklet to build a program from.
   *
   * Queued if the engine has not started, so a caller can open a song before
   * the user has clicked anything and have it play as soon as they do.
   */
  load(doc: StudioProject): void {
    this.send({ type: "load", doc });
  }

  setParam(nodeId: string, param: string, value: number): void {
    this.send({ type: "param", nodeId, param, value });
  }

  /** Refresh notes without reconstructing instruments or resetting transport. */
  setPlaylist(doc: StudioProject): void {
    this.send({ type: "playlist", doc });
  }

  play(): void {
    this.send({ type: "transport", action: "play" });
  }

  pause(): void {
    this.send({ type: "transport", action: "stop" });
  }

  seek(tick: number): void {
    this.send({ type: "transport", action: "seek", tick });
  }

  setLoop(startTick: number, endTick: number, enabled: boolean): void {
    this.send({ type: "loop", startTick, endTick, enabled });
  }

  /** Tells the engine which channels solo has silenced. */
  setSolo(silent: string[]): void {
    this.send({ type: "solo", silent });
  }

  setTempo(bpm: number): void {
    this.send({ type: "tempo", bpm });
  }

  reset(): void {
    this.send({ type: "reset" });
  }

  private send(message: ToWorklet): void {
    if (!this.node) {
      // Only the most recent load is worth keeping: an earlier document has
      // been superseded, and replaying every intermediate parameter move would
      // be noise.
      if (message.type === "load") {
        this.queued = this.queued.filter(
          (queued) =>
            queued.type === "transport" || queued.type === "meter-interval",
        );
        // A transport command must never run before its document is loaded.
        this.queued.unshift(message);
        return;
      }
      this.queued.push(message);
      return;
    }
    this.node.port.postMessage(message);
  }

  private receive(message: FromWorklet): void {
    switch (message.type) {
      case "meters":
        this.options.onMeters?.(message.values, message.tick, message.playing);
        break;
      case "stats":
        this.options.onStats?.(message.load, message.overruns);
        break;
      case "loaded":
        this.options.onLoaded?.(message.unknownTypes, message.latency);
        break;
      case "error":
        this.options.onError?.(message.message);
        break;
    }
  }

  private setStatus(status: EngineStatus): void {
    if (this.status === status) return;
    this.status = status;
    this.options.onStatus?.(status);
  }
}

declare global {
  interface Window {
    webkitAudioContext?: typeof AudioContext;
  }
}
