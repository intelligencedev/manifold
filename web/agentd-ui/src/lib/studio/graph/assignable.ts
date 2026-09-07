import type { PortKind } from "@/lib/studio/engine/nodes";

import type { ResolvedPort } from "./portTypes";

/**
 * Whether one port may feed another, and if not, why not.
 *
 * **Every refusal carries a reason fit to show a user.** "Invalid connection"
 * tells someone that they were wrong without telling them what would be right,
 * which is the worst of both — they cannot act on it, and they cannot tell
 * whether they hit a rule or a bug. "a stereo output cannot feed a control
 * input" is a sentence someone can do something about.
 *
 * The rules are deliberately permissive where a musician would expect them to
 * be. Mono into stereo is fine and the compiler adapts it. Audio into a
 * parameter is fine — that is audio-rate modulation, and refusing it would rule
 * out a whole family of patches that modular synthesists reach for constantly.
 * What gets refused is what cannot be given a sensible meaning.
 */

export interface Assignability {
  ok: boolean;
  /** Present when `ok` is false. A complete sentence, lower case, no full stop. */
  reason?: string;
  /** Present when the connection is legal but lossy or surprising. */
  warning?: string;
}

const KIND_LABEL: Record<PortKind, string> = {
  audio: "audio",
  control: "control",
  event: "event",
};

export function assignable(
  from: ResolvedPort,
  to: ResolvedPort,
): Assignability {
  if (!from.found) return { ok: false, reason: from.reason };
  if (!to.found) return { ok: false, reason: to.reason };

  // Modulation targets. Audio and control both carry a signal, so both can
  // drive a parameter; audio-rate modulation is a technique, not an accident.
  if (to.isParam) {
    if (from.kind === "event") {
      return {
        ok: false,
        reason: `events cannot drive the "${to.param}" parameter — use a note-to-control node`,
      };
    }
    if (from.kind === "audio" && from.channels > 1) {
      return {
        ok: true,
        warning: `only the left channel modulates "${to.param}"`,
      };
    }
    return { ok: true };
  }

  if (from.kind !== to.kind) {
    // Control into audio is the one worth naming specifically: it is a common
    // slip, and the fix — target a parameter instead — is not obvious.
    if (from.kind === "control" && to.kind === "audio") {
      return {
        ok: false,
        reason:
          "a control output cannot feed an audio input — drop it on a parameter instead",
      };
    }
    return {
      ok: false,
      reason: `${KIND_LABEL[from.kind]} cannot feed a ${KIND_LABEL[to.kind]} input`,
    };
  }

  if (from.kind === "audio") {
    if (from.channels > to.channels) {
      // Not refused: summing to mono is a real thing to want, and refusing it
      // would send people looking for a downmix node that does not exist yet.
      return {
        ok: true,
        warning: `${from.channels} channels will be summed to ${to.channels}`,
      };
    }
  }

  return { ok: true };
}
