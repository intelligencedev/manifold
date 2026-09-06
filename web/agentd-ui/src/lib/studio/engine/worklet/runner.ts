import { buildProgram } from "../build";
import { kernelName } from "../kernel";
import { AudioBus } from "../core/bus";
import { Engine } from "../core/engine";
import { compilePlaylist } from "../core/playlist";
import { Sequencer } from "../core/sequencer";
import { Transport } from "../core/transport";
import { isMetered } from "../nodes/mix";
import type { EngineNode } from "../core/node";
import { MeterMap, TempoMap } from "@/lib/studio/time";
import {
  DEFAULT_METER_INTERVAL_MS,
  type FromWorklet,
  type ToWorklet,
} from "./protocol";

/**
 * Everything the audio worklet does, minus the worklet.
 *
 * `AudioWorkletProcessor` cannot be constructed outside an
 * `AudioWorkletGlobalScope`, so a processor with logic inside it is untestable
 * — and the audio path is the last place to accept untested code. All of it
 * lives here, in a plain class driven by ordinary function calls, and the
 * processor is a shell that forwards messages and buffers.
 */
export class EngineRunner {
  private readonly sampleRate: number;
  private readonly blockSize: number;

  private engine: Engine;
  private transport: Transport;
  private readonly sequencer = new Sequencer();
  private nodes = new Map<string, EngineNode>();
  private readonly output: AudioBus;

  /**
   * Channels silenced by solo.
   *
   * Kept so the state survives a program rebuild: nodes are recreated when the
   * graph changes, and a newly built channel would come back unsilenced while
   * the user still had another track soloed.
   */
  private soloSilent = new Set<string>();

  private meterIntervalSamples: number;
  private samplesSinceReport = 0;

  /** Rolling render-time statistics, reported alongside meters. */
  private busiestBlock = 0;
  private blocksThisWindow = 0;
  private totalLoad = 0;
  private overruns = 0;

  constructor(
    sampleRate: number,
    blockSize: number,
    private readonly post: (message: FromWorklet) => void,
    private readonly now: () => number = () => Date.now(),
  ) {
    this.sampleRate = sampleRate;
    this.blockSize = blockSize;
    this.engine = new Engine(sampleRate, blockSize);
    this.transport = new Transport({
      sampleRate,
      tempo: new TempoMap([{ tick: 0, bpm: 120, curve: "step" }]),
      meter: new MeterMap([{ bar: 1, numerator: 4, denominator: 4 }]),
    });
    this.output = new AudioBus(2, blockSize);
    this.meterIntervalSamples = Math.round(
      (DEFAULT_METER_INTERVAL_MS / 1000) * sampleRate,
    );
  }

  /** Handles one message from the main thread. */
  handle(message: ToWorklet): void {
    switch (message.type) {
      case "load":
        this.load(message);
        break;

      case "param": {
        const node = this.nodes.get(message.nodeId);
        if (!node) return;
        // Delivered at frame 0 of the next block. Sample-accurate automation
        // comes from the sequencer; this path is a control surface being moved,
        // where block resolution is already finer than a hand can manage.
        this.engine.queueFor(message.nodeId).pushParam({
          frame: 0,
          param: message.param,
          value: message.value,
        });
        break;
      }

      case "playlist":
        try {
          this.sequencer.replacePlaylist(
            compilePlaylist(message.doc),
            this.transport.tick,
            this.transport.isPlaying,
            (id) => this.engine.queueFor(id),
          );
        } catch (error) {
          this.post({ type: "error", message: String(error) });
        }
        break;

      case "transport":
        if (message.action === "play") this.transport.play();
        if (message.action === "stop") {
          this.transport.stop();
          // Stopping must silence held notes, or the last chord sustains
          // forever.
          this.sequencer.allNotesOff((id) => this.engine.queueFor(id));
        }
        if (message.action === "seek") {
          this.sequencer.allNotesOff((id) => this.engine.queueFor(id));
          this.transport.seek(message.tick ?? 0);
        }
        break;

      case "loop":
        this.transport.setLoop({
          startTick: message.startTick,
          endTick: message.endTick,
          enabled: message.enabled,
        });
        break;

      case "tempo":
        this.transport.setTempo(
          new TempoMap([{ tick: 0, bpm: message.bpm, curve: "step" }]),
        );
        break;

      case "solo": {
        const silent = new Set(message.silent);
        for (const [id, node] of this.nodes) {
          const channel = node as { setMutedBySolo?: (muted: boolean) => void };
          channel.setMutedBySolo?.(silent.has(id));
        }
        this.soloSilent = silent;
        break;
      }

      case "meter-interval":
        this.meterIntervalSamples = Math.max(
          1,
          Math.round((message.ms / 1000) * this.sampleRate),
        );
        break;

      case "reset":
        this.engine.reset();
        this.sequencer.allNotesOff((id) => this.engine.queueFor(id));
        this.transport.seek(0);
        break;
    }
  }

  private load(message: Extract<ToWorklet, { type: "load" }>): void {
    try {
      const built = buildProgram(message.doc, {
        sampleRate: this.sampleRate,
        blockSize: this.blockSize,
      });

      // Rebuilt instruments have no held voices. Release the old bookkeeping
      // and chase notes spanning the current playhead into the new program.
      const playlist = compilePlaylist(message.doc);
      this.sequencer.allNotesOff((id) => this.engine.queueFor(id));
      this.nodes = built.nodes;
      this.engine.setProgram(built.program);
      this.sequencer.replacePlaylist(
        playlist,
        this.transport.tick,
        this.transport.isPlaying,
        (id) => this.engine.queueFor(id),
      );

      const settings = message.doc.settings;
      this.transport.setTempo(
        new TempoMap(
          (message.doc.tempo_map ?? []).map((event) => ({
            tick: event.tick,
            bpm: event.bpm,
            curve: event.curve,
          })),
        ),
      );
      this.transport.setMeter(new MeterMap(message.doc.time_signatures ?? []));
      if (settings?.loop) {
        this.transport.setLoop({
          startTick: settings.loop.start_tick,
          endTick: settings.loop.end_tick,
          enabled: settings.loop.enabled,
        });
      }

      // Reapplied after a rebuild: the nodes above are new objects and know
      // nothing about a solo that is still in effect.
      for (const [id, node] of this.nodes) {
        const channel = node as { setMutedBySolo?: (muted: boolean) => void };
        channel.setMutedBySolo?.(this.soloSilent.has(id));
      }

      this.post({
        type: "loaded",
        unknownTypes: built.unknownTypes,
        latency: built.program.latency,
        nodeCount: built.nodes.size,
        // Reported from inside the worklet on purpose. AudioWorkletGlobalScope
        // has a minimal API surface, so a kernel that works on the main thread
        // can still fall back to scalar here — silently, in the one place the
        // SIMD path is meant to pay off.
        kernel: kernelName(),
      });
    } catch (error) {
      // A compile failure must not take the audio thread down: the previous
      // program keeps playing and the user is told what is wrong.
      this.post({
        type: "error",
        message: error instanceof Error ? error.message : String(error),
      });
    }
  }

  /**
   * Renders one block into the host's output channels.
   *
   * Returns true to keep the processor alive. The audio thread never throws:
   * an exception here would silence the whole context, so a failure degrades to
   * silence for one block and is reported instead.
   */
  render(channels: Float32Array[]): boolean {
    const started = this.now();

    try {
      const segments = this.transport.advance(this.blockSize);
      this.sequencer.render(this.transport, segments, (id) =>
        this.engine.queueFor(id),
      );
      this.engine.process(
        this.output,
        segments[0]?.startTick ?? 0,
        this.transport.isPlaying,
      );

      for (let c = 0; c < channels.length; c++) {
        channels[c].set(
          this.output.channels[Math.min(c, this.output.channelCount - 1)],
        );
      }
    } catch (error) {
      for (const channel of channels) channel.fill(0);
      this.post({
        type: "error",
        message: error instanceof Error ? error.message : String(error),
      });
    }

    this.trackLoad(this.now() - started);
    this.maybeReport();
    return true;
  }

  private trackLoad(elapsedMs: number): void {
    const budgetMs = (this.blockSize / this.sampleRate) * 1000;
    const load = budgetMs > 0 ? elapsedMs / budgetMs : 0;

    this.totalLoad += load;
    this.blocksThisWindow++;
    if (load > this.busiestBlock) this.busiestBlock = load;
    // Over budget means the block took longer to compute than to play, which is
    // the definition of an xrun and will be heard as a dropout.
    if (load >= 1) this.overruns++;
  }

  private maybeReport(): void {
    this.samplesSinceReport += this.blockSize;
    if (this.samplesSinceReport < this.meterIntervalSamples) return;
    this.samplesSinceReport = 0;

    const values: Record<string, { peak: number[]; rms: number[] }> = {};
    for (const [id, node] of this.nodes) {
      if (!isMetered(node)) continue;
      values[id] = {
        peak: node.peakMeter.map((meter) => meter.value),
        rms: node.rmsMeter.map((meter) => meter.value),
      };
    }

    this.post({
      type: "meters",
      values,
      tick: this.transport.tick,
      playing: this.transport.isPlaying,
    });

    this.post({
      type: "stats",
      load:
        this.blocksThisWindow > 0 ? this.totalLoad / this.blocksThisWindow : 0,
      overruns: this.overruns,
    });

    this.busiestBlock = 0;
    this.blocksThisWindow = 0;
    this.totalLoad = 0;
    this.overruns = 0;
  }

  /** Exposed for tests and diagnostics. */
  get transportTick(): number {
    return this.transport.tick;
  }

  get nodeCount(): number {
    return this.nodes.size;
  }
}
