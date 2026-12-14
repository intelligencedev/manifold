// @ts-nocheck
import { routeSpeech } from "@/lib/audioOutput";
import { serverEngine as supertonicEngine } from "./serverEngine";
import type { SupertonicTtsSettings } from "./settings";

type StreamerOptions = {
  getSettings: () => SupertonicTtsSettings;
  isEnabledForSession: (sessionId: string) => boolean;
  isRealtimeSession?: (sessionId: string) => boolean;
  onPlaybackStateChange?: (sessionId: string, speaking: boolean) => void;
};

type ActiveStream = {
  sessionId: string;
  messageId: string;
  buffer: string;
  spokenLength: number;
  finalized: boolean;
  queue: string[];
  abort: AbortController;
  running: boolean;
  generation: number;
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
  private generation = 0;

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
      queue: [],
      abort: new AbortController(),
      running: false,
      generation: ++this.generation,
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
    stream.buffer += delta;
    this.enqueueReady(stream, false);
    void this.pump(stream);
    this.scheduleRealtimeFlush(stream);
  }

  finalize(sessionId: string, messageId: string, fullText?: string) {
    if (!this.options.isEnabledForSession(sessionId)) return;
    let stream = this.streams.get(sessionId);
    if (!stream || stream.messageId !== messageId) {
      this.begin(sessionId, messageId);
      stream = this.streams.get(sessionId)!;
      if (fullText) stream.buffer = fullText;
    } else if (fullText && fullText.length >= stream.buffer.length) {
      stream.buffer = fullText;
    }
    if (stream.flushTimer) clearTimeout(stream.flushTimer);
    stream.flushTimer = undefined;
    stream.finalized = true;
    this.enqueueReady(stream, true);
    void this.pump(stream);
  }

  /**
   * Discard the last `chars` characters of buffered text for a message that
   * the harness rejected. Trims the buffer, clamps the spoken cursor, and drops
   * any not-yet-synthesized chunks derived from the rejected text. Audio that
   * already started playing cannot be recalled — but in the chat (guarded_chat)
   * flow the spoken final answer is never rejected, so this is a rare cleanup.
   */
  rollback(sessionId: string, messageId: string, chars: number) {
    if (chars <= 0) return;
    const stream = this.streams.get(sessionId);
    if (!stream || stream.messageId !== messageId) return;
    const newLength = Math.max(0, stream.buffer.length - chars);
    stream.buffer = stream.buffer.slice(0, newLength);
    stream.spokenLength = Math.min(stream.spokenLength, stream.buffer.length);
    // Queued chunks were extracted from the (now-trimmed) tail; drop the ones
    // that have not been synthesized yet so the rejected text is not spoken.
    stream.queue = [];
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
      stream.queue = [];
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

    return new Promise((resolve) => {
      const poll = () => {
        if (!this.scheduled.some((entry) => entry.sessionId === sessionId)) {
          resolve();
          return;
        }
        const now = this.audioCtx?.currentTime || 0;
        if (now >= deadline) {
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

  private enqueueReady(stream: ActiveStream, forceTail: boolean) {
    const remaining = stream.buffer.slice(stream.spokenLength);
    if (!remaining.trim()) return;
    if (!forceTail && this.speaksWholeMessage()) return;

    if (forceTail) {
      const text = remaining.trim();
      if (text) {
        stream.queue.push(text);
        stream.spokenLength = stream.buffer.length;
      }
      return;
    }

    // Prefer completed sentences; fall back to long clause chunks.
    const sentenceMatch = remaining.match(/^([\s\S]{12,}?[.!?…])(?:\s+|$)/u);
    if (sentenceMatch) {
      const chunk = sentenceMatch[1].trim();
      if (chunk) stream.queue.push(chunk);
      stream.spokenLength += sentenceMatch[0].length;
      // Keep draining if more complete sentences are already buffered.
      this.enqueueReady(stream, false);
      return;
    }

    if (remaining.length >= 220) {
      const cut = remaining.lastIndexOf(" ", 200);
      const end = cut > 40 ? cut : 200;
      const chunk = remaining.slice(0, end).trim();
      if (chunk) stream.queue.push(chunk);
      stream.spokenLength += end;
      this.enqueueReady(stream, false);
    }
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
      stream.queue.push(clause);
      stream.spokenLength += lastWhitespace + 1;
      void this.pump(stream);
    }, 140);
  }

  private async pump(stream: ActiveStream) {
    if (stream.running) return;
    stream.running = true;
    try {
      while (!stream.abort.signal.aborted) {
        const next = stream.queue.shift();
        if (!next) {
          if (stream.finalized) break;
          break;
        }
        await this.speakChunk(stream, next);
      }
    } finally {
      stream.running = false;
      // If more work arrived while speaking, continue.
      if (
        !stream.abort.signal.aborted &&
        (stream.queue.length > 0 ||
          (!stream.finalized &&
            stream.buffer.length - stream.spokenLength >= 12))
      ) {
        this.enqueueReady(stream, stream.finalized);
        if (stream.queue.length) void this.pump(stream);
      } else if (stream.finalized && stream.queue.length === 0) {
        // leave stream entry until next message starts
      }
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
    if (this.audioCtx.state === "suspended") {
      await this.audioCtx.resume();
    }
    await routeSpeech(this.audioCtx);
    return this.audioCtx;
  }

  private async enqueueAudio(
    sessionId: string,
    samples: Float32Array,
    sampleRate: number,
    signal: AbortSignal,
  ) {
    const ctx = await this.ensureAudioContext();
    if (signal.aborted) return;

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
