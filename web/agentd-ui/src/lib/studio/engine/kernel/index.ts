import { scalarKernel } from "./scalar";
import type { Kernel, KernelName } from "./types";
import { createWasmKernel } from "./wasm";

export { scalarKernel } from "./scalar";
export { createWasmKernel } from "./wasm";
export type { Kernel, KernelName } from "./types";

/**
 * The kernel the engine uses.
 *
 * Resolved once, lazily, on first use. SIMD support is detected by compiling the
 * real module rather than by probing for a feature flag: the module either
 * validates on this host or it does not, and that is exactly the question. A
 * separate probe is a second thing that can disagree with the first — and did,
 * in Phase 0, where a hand-assembled probe reported no SIMD on a host that
 * supports it.
 */
let active: Kernel | null = null;

export function kernel(): Kernel {
  if (!active) active = createWasmKernel() ?? scalarKernel;
  return active;
}

/**
 * Forces a kernel, or restores automatic selection with `null`.
 *
 * For tests and for support triage: "does this reproduce with the scalar
 * kernel" is the first question worth asking about an audio bug that only
 * appears on one machine.
 */
export function setKernel(next: Kernel | null): void {
  active = next;
}

export function kernelName(): KernelName {
  return kernel().name;
}
