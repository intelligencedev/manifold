import type { ChatSkillStateEvent } from "@/api/chatEvents";
import type {
  ChatSkillStateDiagnostic,
  ChatSkillStateStep,
} from "@/types/chat";

function plainObject(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function diagnosticsFromEvent(value: unknown): ChatSkillStateDiagnostic[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((entry) => {
    const record = plainObject(entry);
    const code = typeof record.code === "string" ? record.code : "";
    if (!code) return [];
    return [
      {
        severity:
          typeof record.severity === "string" ? record.severity : "error",
        code,
        message: typeof record.message === "string" ? record.message : "",
        path: typeof record.path === "string" ? record.path : undefined,
      },
    ];
  });
}

/** Decodes a `skill_state` stream event into one execution-state transition. */
export function skillStateStepFromEvent(
  event: ChatSkillStateEvent,
): ChatSkillStateStep | null {
  if (typeof event.step !== "number") return null;
  return {
    step: event.step,
    version: typeof event.version === "number" ? event.version : 0,
    state: plainObject(event.state),
    patch: plainObject(event.patch),
    action: typeof event.action === "string" ? event.action : undefined,
    done: event.done === true,
    attempts: typeof event.attempts === "number" ? event.attempts : undefined,
    diagnostics: diagnosticsFromEvent(event.diagnostics),
  };
}

/**
 * Appends a transition, replacing any existing entry for the same step. A step
 * can be re-emitted when a run resumes from its checkpoint, and the replayed
 * transition is the authoritative one.
 */
export function appendSkillStateStep(
  steps: ChatSkillStateStep[] | undefined,
  next: ChatSkillStateStep,
): ChatSkillStateStep[] {
  const out = (steps ?? []).filter((entry) => entry.step !== next.step);
  out.push(next);
  out.sort((a, b) => a.step - b.step);
  return out;
}

export type SkillStateChangeKind = "added" | "changed" | "removed";

export interface SkillStateChange {
  key: string;
  kind: SkillStateChangeKind;
  value?: unknown;
}

/**
 * Summarizes a patch as a list of key changes. Merge semantics decide the kind:
 * a null value deletes, a key absent from the previous state is an addition,
 * and anything else is a change.
 */
export function summarizePatch(
  patch: Record<string, unknown>,
  previousState: Record<string, unknown>,
): SkillStateChange[] {
  return Object.keys(patch)
    .sort()
    .map((key) => {
      const value = patch[key];
      if (value === null) return { key, kind: "removed" as const };
      const kind: SkillStateChangeKind =
        key in previousState ? "changed" : "added";
      return { key, kind, value };
    });
}

/**
 * Reconstructs the state a step started from, so its patch can be described as
 * a diff. The prior step's state is that starting point; step zero began empty.
 */
export function previousStateFor(
  steps: ChatSkillStateStep[],
  index: number,
): Record<string, unknown> {
  return index > 0 ? steps[index - 1].state : {};
}
