/**
 * Conversions between the units a DAW's controls use and the numbers DSP wants.
 */

/** Amplitude below which a signal is treated as silence: -120 dBFS. */
export const SILENCE = 1e-6;

/**
 * Decibels to linear gain.
 *
 * Anything at or below the floor maps to exact zero rather than a very small
 * number, so a fader pulled to -inf produces true silence — a residual
 * 1e-7 would still excite a filter's state and keep a "silent" track from ever
 * being skipped.
 */
export function dbToGain(db: number): number {
  if (db <= -120) return 0;
  return Math.pow(10, db / 20);
}

/** Linear gain to decibels, floored rather than returning -Infinity. */
export function gainToDb(gain: number): number {
  const magnitude = Math.abs(gain);
  if (magnitude < SILENCE) return -120;
  return 20 * Math.log10(magnitude);
}

/**
 * Equal-power stereo panning.
 *
 * `position` runs -1 (hard left) to +1 (hard right). Equal *power* rather than
 * equal amplitude: a linear pan sounds like it dips in the middle, because two
 * uncorrelated signals at half amplitude sum to less perceived loudness than one
 * at full. Squared gains sum to 1 at every position, which is what keeps a
 * sweep sounding level.
 */
export function panGains(position: number): { left: number; right: number } {
  const clamped = Math.max(-1, Math.min(1, position));
  // Map -1..1 onto 0..pi/2.
  const angle = ((clamped + 1) / 2) * (Math.PI / 2);
  return { left: Math.cos(angle), right: Math.sin(angle) };
}

/** MIDI note number to frequency, A4 = note 69 = 440 Hz. */
export function midiToFrequency(note: number, tuning = 440): number {
  return tuning * Math.pow(2, (note - 69) / 12);
}

/** Frequency to MIDI note number, fractional. */
export function frequencyToMidi(frequency: number, tuning = 440): number {
  if (frequency <= 0) return 0;
  return 69 + 12 * Math.log2(frequency / tuning);
}

/**
 * Removes denormals.
 *
 * A filter decaying towards zero eventually produces denormal floats, which on
 * some CPUs are handled in microcode and cost tens of times a normal operation.
 * A reverb tail fading out can therefore make CPU usage *rise*. Flushing to
 * zero below the audible floor avoids it.
 */
export function flushDenormal(value: number): number {
  return Math.abs(value) < 1e-15 ? 0 : value;
}

/** Clamps to the range a sample may occupy before an output stage. */
export function clampSample(value: number): number {
  if (value > 1) return 1;
  if (value < -1) return -1;
  return value;
}
