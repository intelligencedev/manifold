// Types shared by the speech store, streamer and serverEngine. Speech is
// synthesized by the external OpenAI-compatible service configured in
// Settings and streamed through the desktop host; the browser runs no engine.
// The folder name is historical.

export type EngineStatus =
  | "idle"
  | "downloading"
  | "loading"
  | "ready"
  | "error";

export type SynthesizeOptions = {
  text: string;
  signal?: AbortSignal;
  voiceId?: string;
  lang?: string;
  totalSteps?: number;
  speed?: number;
};

export type SynthesizeResult = {
  samples: Float32Array;
  sampleRate: number;
  durationSec: number;
};
