import { routeSpeech } from "@/lib/audioOutput";
import { serverEngine as supertonicEngine } from "./serverEngine";
import type { SupertonicTtsSettings } from "./settings";

const maxSpeechChars = 64 * 1024;
const playbackAheadSec = 3;
const maxSources = 128;

type StreamerOptions = {
  getSettings: () => SupertonicTtsSettings;
  isEnabledForSession: (sessionId: string) => boolean;
  isRealtimeSession?: (sessionId: string) => boolean;
  onPlaybackError?: (message: string) => void;
  onPlaybackStateChange?: (sessionId: string, speaking: boolean) => void;
};

type ActiveStream = {
  sessionId: string;
  messageId: string;
  buffer: string;
  spokenLength: number;
  finalized: boolean;
  flushThrough: number;
  abort: AbortController;
  running: boolean;
  flushTimer?: ReturnType<typeof setTimeout>;
};

type ScheduledSource = {
  source: AudioBufferSourceNode;
  sessionId: string;
  endAt: number;
};

/**
 * Consume assistant text deltas and speak sentence-sized chunks sequentially.
 */
export class SupertonicStreamer {
  private streams = new Map<string, ActiveStream>();
  private audioCtx: AudioContext | null = null;
  private playHead = 0;
  private scheduled: ScheduledSource[] = [];
  private speakingSessions = new Set<string>();
  private options: StreamerOptions;

  constructor(options: StreamerOptions) {
    this.options = options;
  }

  begin(sessionId: string, messageId: string) {
    this.stop(sessionId);
    const stream: ActiveStream = {
      sessionId,
      messageId,
      buffer: "",
      spokenLength: 0,
      finalized: false,
      flushThrough: 0,
      abort: new AbortController(),
      running: false,
    };
    this.streams.set(sessionId, stream);
  }

  pushDelta(sessionId: string, messageId: string, delta: string) {
    if (!delta) return;
    if (!this.options.isEnabledForSession(sessionId)) return;
    let stream = this.streams.get(sessionId);
    if (!stream || stream.messageId !== messageId) {
      this.begin(sessionId, messageId);
      stream = this.streams.get(sessionId)!;
    }
    if (stream.finalized) return;
    if (stream.buffer.length + delta.length > maxSpeechChars) {
      this.rejectOversize(stream);
      return;
    }
    stream.buffer += delta;
    void this.pump(stream);
    this.scheduleRealtimeFlush(stream);
  }

  finalize(sessionId: string, messageId: string, fullText?: string) {
    if (!this.options.isEnabledForSession(sessionId)) return;
    let stream = this.streams.get(sessionId);
    if (!stream || stream.messageId !== messageId) {
      this.begin(sessionId, messageId);
      stream = this.streams.get(sessionId)!;
    }
    if (stream.finalized) return;
    if (fullText && fullText.length > maxSpeechChars) {
      this.rejectOversize(stream);
      return;
    }
    if (fullText && fullText.length >= stream.buffer.length) {
      stream.buffer = fullText;
    }
    if (stream.flushTimer) clearTimeout(stream.flushTimer);
    stream.flushTimer = undefined;
    stream.finalized = true;
    void this.pump(stream);
  }

  private rejectOversize(stream: ActiveStream) {
    this.stop(stream.sessionId);
    // Keep only the message identity so a late final cannot replay a suffix.
    stream.buffer = "";
    stream.finalized = true;
    this.streams.set(stream.sessionId, stream);
    this.options.onPlaybackError?.(
      "Reply too long for speech. Read it in chat.",
    );
  }

  rollback(sessionId: string, messageId: string, chars: number) {
    if (chars <= 0) return;
    const stream = this.streams.get(sessionId);
    if (!stream || stream.messageId !== messageId || stream.finalized) return;
    const length = Math.max(0, stream.buffer.length - chars);
    stream.buffer = stream.buffer.slice(0, length);
    stream.flushThrough = Math.min(length, stream.flushThrough);
    if (length < stream.spokenLength) {
      // Previously accepted text is already in synthesis or scheduled. Silence
      // it immediately and continue at the correction without repeating it.
      this.begin(sessionId, messageId);
      const replacement = this.streams.get(sessionId)!;
      replacement.buffer = stream.buffer;
      replacement.spokenLength = length;
      return;
    }
    this.scheduleRealtimeFlush(stream);
  }

  stop(sessionId?: string) {
    if (sessionId) {
      const stream = this.streams.get(sessionId);
      if (stream) {
        if (stream.flushTimer) clearTimeout(stream.flushTimer);
        stream.abort.abort();
        this.streams.delete(sessionId);
      }
    } else {
      for (const stream of this.streams.values()) {
        if (stream.flushTimer) clearTimeout(stream.flushTimer);
        stream.abort.abort();
      }
      this.streams.clear();
    }
    const stopping = sessionId
      ? this.scheduled.filter((entry) => entry.sessionId === sessionId)
      : this.scheduled;
    this.scheduled = sessionId
      ? this.scheduled.filter((entry) => entry.sessionId !== sessionId)
      : [];
    for (const entry of stopping) {
      try {
        entry.source.stop();
      } catch {
        // already stopped
      }
    }
    this.recalculatePlayHead();
    if (sessionId) {
      this.setPlaybackState(sessionId, false);
    } else {
      for (const activeSessionId of [...this.speakingSessions]) {
        this.setPlaybackState(activeSessionId, false);
      }
    }
  }

  /**
   * Stop generating further speech but let already-scheduled audio finish so
   * barge-in can complete the current sentence instead of cutting mid-phrase.
   * Resolves when playback for the session is idle (or after a safety timeout).
   */
  gracefulStop(sessionId: string): Promise<void> {
    const stream = this.streams.get(sessionId);
    if (stream) {
      if (stream.flushTimer) clearTimeout(stream.flushTimer);
      stream.flushTimer = undefined;
      stream.finalized = true;
      // Abort in-flight synthesis so later sentences are never queued.
      stream.abort.abort();
      this.streams.delete(sessionId);
    }

    const remaining = this.scheduled.filter(
      (entry) => entry.sessionId === sessionId,
    );
    if (!remaining.length) {
      this.setPlaybackState(sessionId, false);
      return Promise.resolve();
    }

    const deadline =
      remaining.reduce((latest, entry) => Math.max(latest, entry.endAt), 0) +
      0.08;

    // A suspended context has a stationary audio clock.
    const until = performance.now() + 1000 * (playbackAheadSec + 2);
    return new Promise((resolve) => {
      const poll = () => {
        if (!remaining.some((entry) => this.scheduled.includes(entry))) {
          resolve();
          return;
        }
        const now = this.audioCtx?.currentTime || 0;
        if (now >= deadline || performance.now() >= until) {
          // Safety net so a stuck buffer cannot block the next user turn.
          this.stop(sessionId);
          resolve();
          return;
        }
        setTimeout(poll, 40);
      };
      poll();
    });
  }

  dispose() {
    this.stop();
    const ctx = this.audioCtx;
    this.audioCtx = null;
    if (ctx && ctx.state !== "closed") void ctx.close().catch(() => {});
  }

  async unlockAudio() {
    await this.ensureAudioContext();
  }

  /**
   * "message" chunking holds everything back until finalize, so the reply
   * reaches the backend as a single request.
   *
   * Splitting per sentence is lower latency and sounds identical on backends
   * whose voice is a fixed style embedding (supertonic, born). But an LM+codec
   * backend re-derives voice characteristics on every request, so consecutive
   * sentences arrive in audibly different voices — and a seed does not
   * necessarily pin it, since such a server may reseed per request regardless.
   */
  private speaksWholeMessage(): boolean {
    return this.options.getSettings().streamChunking === "message";
  }

  // Pull one chunk only when synthesis can accept it. The transcript is the
  // only queue, so rollback cannot leave separate copies waiting for playback.
  private nextChunk(stream: ActiveStream): string {
    const remaining = stream.buffer.slice(stream.spokenLength);
    if (!remaining.trim()) return "";
    let end = 0;
    if (this.speaksWholeMessage()) {
      if (!stream.finalized) return "";
      end = remaining.length;
    } else {
      const sentence = remaining.match(/^[\s\S]{12,}?[.!?…](?:\s+|$)/u);
      if (sentence) end = sentence[0].length;
      else if (remaining.length >= 220) {
        const cut = remaining.lastIndexOf(" ", 200);
        end = cut > 40 ? cut : 200;
      } else if (stream.finalized) end = remaining.length;
      else if (stream.flushThrough > stream.spokenLength)
        end = stream.flushThrough - stream.spokenLength;
    }
    stream.spokenLength += end;
    return remaining.slice(0, end).trim();
  }

  private scheduleRealtimeFlush(stream: ActiveStream) {
    if (!this.options.isRealtimeSession?.(stream.sessionId)) return;
    // The clause flush exists to cut latency further; in whole-message mode it
    // would defeat the setting by splitting the reply anyway.
    if (this.speaksWholeMessage()) return;
    if (stream.flushTimer) clearTimeout(stream.flushTimer);
    if (stream.finalized || stream.abort.signal.aborted) return;
    stream.flushTimer = setTimeout(() => {
      stream.flushTimer = undefined;
      if (stream.abort.signal.aborted) return;
      const remaining = stream.buffer.slice(stream.spokenLength);
      const lastWhitespace = remaining.lastIndexOf(" ");
      if (lastWhitespace < 0) return;
      const clause = remaining.slice(0, lastWhitespace + 1).trim();
      const words = clause.split(/\s+/u).filter(Boolean);
      if (clause.length < 18 && words.length < 4) return;
      stream.flushThrough = stream.spokenLength + lastWhitespace + 1;
      void this.pump(stream);
    }, 140);
  }

  private async pump(stream: ActiveStream) {
    if (stream.running) return;
    stream.running = true;
    try {
      while (!stream.abort.signal.aborted) {
        const next = this.nextChunk(stream);
        if (!next) break;
        await this.speakChunk(stream, next);
      }
    } catch {
      // The stream reader rejects on abort, including normal barge-in.
      if (!stream.abort.signal.aborted) {
        this.stop(stream.sessionId);
        this.options.onPlaybackError?.(
          "Speech playback stopped. Check the audio device.",
        );
      }
    } finally {
      stream.running = false;
      if (stream.finalized) stream.buffer = "";
    }
  }

  private async speakChunk(stream: ActiveStream, text: string) {
    if (stream.abort.signal.aborted) return;

    // Text only: voice, language, steps and speed are server config now, so
    // sending client copies could only ever contradict what the operator set.
    await supertonicEngine.synthesizeStream(
      { text, signal: stream.abort.signal },
      async (samples, sampleRate) => {
        if (stream.abort.signal.aborted || !samples.length) return;
        await this.enqueueAudio(
          stream.sessionId,
          samples,
          sampleRate,
          stream.abort.signal,
        );
      },
    );
  }

  private async ensureAudioContext(): Promise<AudioContext> {
    if (!this.audioCtx) {
      const Ctx =
        window.AudioContext ||
        (window as typeof window & { webkitAudioContext?: typeof AudioContext })
          .webkitAudioContext;
      if (!Ctx) throw new Error("Web Audio API is unavailable");
      this.audioCtx = new Ctx();
      this.playHead = this.audioCtx.currentTime;
    }
    const ctx = this.audioCtx;
    if (ctx.state === "suspended") await ctx.resume();
    if (ctx !== this.audioCtx) throw new DOMException("Stopped", "AbortError");
    await routeSpeech(ctx);
    return ctx;
  }

  private async enqueueAudio(
    sessionId: string,
    samples: Float32Array,
    sampleRate: number,
    signal: AbortSignal,
  ) {
    const ctx = await this.ensureAudioContext();
    if (signal.aborted) return;

    // Backpressure reaches the stream reader. Also bound the number of
    // sources for backends that deliver many very short frames.
    for (let offset = 0; offset < samples.length; offset += sampleRate) {
      const deadline = performance.now() + 8000;
      while (
        this.scheduled.length >= maxSources ||
        this.playHead - ctx.currentTime >= playbackAheadSec
      ) {
        if (signal.aborted) return;
        if (performance.now() >= deadline) throw new Error("Playback stalled");
        await new Promise<void>((resolve) => setTimeout(resolve, 25));
      }
      if (signal.aborted) return;
      this.schedule(
        ctx,
        sessionId,
        samples.subarray(offset, offset + sampleRate),
        sampleRate,
      );
    }
  }

  private schedule(
    ctx: AudioContext,
    sessionId: string,
    samples: Float32Array,
    sampleRate: number,
  ) {
    const buffer = ctx.createBuffer(1, samples.length, sampleRate);
    const channel = new Float32Array(samples);
    buffer.copyToChannel(channel, 0);

    const source = ctx.createBufferSource();
    source.buffer = buffer;
    source.connect(ctx.destination);

    const startAt = Math.max(ctx.currentTime + 0.02, this.playHead);
    source.start(startAt);
    this.playHead = startAt + buffer.duration;
    const scheduled = { source, sessionId, endAt: this.playHead };
    this.scheduled.push(scheduled);
    this.setPlaybackState(sessionId, true);
    source.onended = () => {
      this.scheduled = this.scheduled.filter((entry) => entry !== scheduled);
      if (!this.scheduled.some((entry) => entry.sessionId === sessionId)) {
        this.setPlaybackState(sessionId, false);
      }
      this.recalculatePlayHead();
    };
  }

  private recalculatePlayHead() {
    const currentTime = this.audioCtx?.currentTime || 0;
    this.playHead = this.scheduled.reduce(
      (latest, entry) => Math.max(latest, entry.endAt),
      currentTime,
    );
  }

  private setPlaybackState(sessionId: string, speaking: boolean) {
    const alreadySpeaking = this.speakingSessions.has(sessionId);
    if (speaking === alreadySpeaking) return;
    if (speaking) this.speakingSessions.add(sessionId);
    else this.speakingSessions.delete(sessionId);
    this.options.onPlaybackStateChange?.(sessionId, speaking);
  }
}
