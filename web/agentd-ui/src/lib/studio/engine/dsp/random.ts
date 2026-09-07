/**
 * Seeded pseudo-random numbers.
 *
 * `Math.random` cannot appear anywhere in the engine: a noise oscillator, a
 * humanised velocity or a dithered export would differ between the realtime and
 * offline renders of the same project, and a golden file would never reproduce.
 * Randomness is therefore always seeded and always explicit.
 *
 * xorshift128 rather than a larger generator: it is fast enough to call per
 * sample, has no state to allocate, and its quality is far beyond what noise
 * generation and humanisation need.
 */
export class Random {
  private a: number;
  private b: number;
  private c: number;
  private d: number;

  constructor(seed = 0x9e3779b9) {
    // Splitmix-style seeding so a small seed like 1 still produces a
    // well-distributed state rather than a long run of near-zero output.
    let x = seed >>> 0;
    const next = () => {
      x = (x + 0x9e3779b9) >>> 0;
      let z = x;
      z = Math.imul(z ^ (z >>> 16), 0x21f0aaad) >>> 0;
      z = Math.imul(z ^ (z >>> 15), 0x735a2d97) >>> 0;
      return (z ^ (z >>> 15)) >>> 0;
    };
    this.a = next();
    this.b = next();
    this.c = next();
    this.d = next();
  }

  /** The next 32-bit unsigned integer. */
  nextUint32(): number {
    let t = this.d;
    const s = this.a;
    this.d = this.c;
    this.c = this.b;
    this.b = s;
    t ^= t << 11;
    t ^= t >>> 8;
    this.a = (t ^ s ^ (s >>> 19)) >>> 0;
    return this.a;
  }

  /** A float in [0, 1). */
  nextFloat(): number {
    return this.nextUint32() / 4294967296;
  }

  /** A float in [-1, 1), which is the range audio wants. */
  nextBipolar(): number {
    return this.nextFloat() * 2 - 1;
  }

  /** Restores the generator to a known state, for a seek or a re-render. */
  reseed(seed: number): void {
    const fresh = new Random(seed);
    this.a = fresh.a;
    this.b = fresh.b;
    this.c = fresh.c;
    this.d = fresh.d;
  }
}
