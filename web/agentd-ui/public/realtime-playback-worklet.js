class ManifoldRealtimePlaybackProcessor extends AudioWorkletProcessor {
  constructor() {
    super();
    this.capacity = Math.max(48000 * 12, Math.round(sampleRate * 12));
    this.ring = new Float32Array(this.capacity);
    this.readPos = 0;
    this.writePos = 0;
    this.buffered = 0;
    this.fadeRemaining = 0;
    this.fadeTotal = Math.max(1, Math.round(sampleRate * 0.005));
    this.framesSinceReport = 0;
    this.reportIntervalFrames = Math.max(1, Math.round((sampleRate * 0.05) / 128));
    this.lastSpeaking = false;

    this.port.onmessage = (event) => {
      const data = event.data;
      if (!data || typeof data !== "object") return;
      if (data.type === "flush") {
        if (this.buffered > 0) {
          this.fadeRemaining = Math.min(this.fadeTotal, this.buffered);
        } else {
          this.reset();
        }
        return;
      }
      if (data.type === "chunk" && data.samples instanceof Float32Array) {
        this.fadeRemaining = 0;
        this.enqueue(data.samples);
      }
    };
  }

  reset() {
    this.readPos = 0;
    this.writePos = 0;
    this.buffered = 0;
    this.fadeRemaining = 0;
  }

  enqueue(samples) {
    if (!samples.length) return;
    // Drop oldest audio if buffer would overflow.
    if (samples.length >= this.capacity) {
      const start = samples.length - this.capacity;
      this.ring.set(samples.subarray(start), 0);
      this.readPos = 0;
      this.writePos = 0;
      this.buffered = this.capacity;
      return;
    }
    const overflow = this.buffered + samples.length - this.capacity;
    if (overflow > 0) {
      this.readPos = (this.readPos + overflow) % this.capacity;
      this.buffered -= overflow;
    }
    const firstPart = Math.min(samples.length, this.capacity - this.writePos);
    this.ring.set(samples.subarray(0, firstPart), this.writePos);
    const remaining = samples.length - firstPart;
    if (remaining > 0) {
      this.ring.set(samples.subarray(firstPart), 0);
    }
    this.writePos = (this.writePos + samples.length) % this.capacity;
    this.buffered += samples.length;
  }

  process(_inputs, outputs) {
    const output = outputs[0]?.[0];
    if (!output) return true;

    let sumSq = 0;
    const n = output.length;
    for (let i = 0; i < n; i += 1) {
      if (this.buffered > 0) {
        let sample = this.ring[this.readPos];
        this.readPos = (this.readPos + 1) % this.capacity;
        this.buffered -= 1;
        if (this.fadeRemaining > 0) {
          sample *= this.fadeRemaining / this.fadeTotal;
          this.fadeRemaining -= 1;
          if (this.fadeRemaining === 0) {
            this.reset();
          }
        }
        output[i] = sample;
        sumSq += sample * sample;
      } else {
        output[i] = 0;
      }
    }

    const speaking = this.buffered > 0 || sumSq > 1e-8;
    this.framesSinceReport += 1;
    if (
      this.framesSinceReport >= this.reportIntervalFrames ||
      speaking !== this.lastSpeaking
    ) {
      this.framesSinceReport = 0;
      this.lastSpeaking = speaking;
      const rms = Math.sqrt(sumSq / n);
      this.port.postMessage({
        type: "status",
        speaking,
        level: Math.min(1, rms * 4.5),
      });
    }
    return true;
  }
}

registerProcessor(
  "manifold-realtime-playback",
  ManifoldRealtimePlaybackProcessor,
);
