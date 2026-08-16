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

/** Processor name registered by the worklet; must match processor.ts. */
export const STUDIO_WORKLET_PROCESSOR = "manifold-studio-engine";
