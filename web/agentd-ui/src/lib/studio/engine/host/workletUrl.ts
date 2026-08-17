/**
 * Resolves the built Studio worklet bundle.
 *
 * The `?url` import makes Vite fingerprint the generated file into
 * dist/assets/, so a released worklet is content-addressed and cannot be served
 * stale from an immutable cache the way a public/ asset would be.
 *
 * The generated file is git-ignored and produced by `pnpm build:worklet`, which
 * runs automatically before `dev` and `build`.
 */
import workletUrl from "@/generated/studio-engine.worklet.js?url";

export const STUDIO_WORKLET_URL: string = workletUrl;

// The processor name lives in worklet/protocol.ts, imported by both the host
// and the processor, so the two cannot drift.
export { STUDIO_PROCESSOR_NAME } from "../worklet/protocol";
