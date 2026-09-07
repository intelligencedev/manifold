import type { Diagnostic } from "./validate";

/**
 * One list from several sources.
 *
 * Problems reach the user from four places that know nothing about each other:
 * the graph validator, the engine's compiler, the engine's runtime, and the
 * sync layer. Showing them in four places would mean four things to check when
 * something is wrong, and a user who has to check four places checks none.
 *
 * Merging is not just concatenation. Two rules matter:
 *
 *   - **Severity first, then source order.** A user scanning the strip must hit
 *     the thing preventing playback before the thing that is merely untidy.
 *   - **Stable within a severity.** A list that reshuffles as the engine's load
 *     figure changes is one people stop reading, so runtime figures never
 *     reorder the errors above them.
 */

export type StripSeverity = "error" | "warning" | "info";

export interface StripEntry {
  id: string;
  severity: StripSeverity;
  message: string;
  /** What to select when the entry is clicked. */
  nodeId?: string;
  edgeId?: string;
}

export interface DiagnosticSources {
  /** From the graph validator. */
  graph: Diagnostic[];
  /** The engine's last reported error, if any. */
  engineError?: string;
  /** Node types the engine could not build. */
  unsupported?: string[];
  /** Blocks that missed their deadline since the last report. */
  overruns?: number;
  /** Fraction of the audio deadline used, 0..1. */
  load?: number;
  /** The sync layer's last error. */
  syncError?: string;
  /** The offline renderer's last error. */
  renderError?: string;
}

/**
 * Load above which the strip warns.
 *
 * 0.8 rather than 1.0, because at 1.0 the dropout has already happened. The
 * point of showing load at all is to say "you are about to run out" while there
 * is still something the user can do about it.
 */
export const LOAD_WARNING = 0.8;

export function collectDiagnostics(sources: DiagnosticSources): StripEntry[] {
  const errors: StripEntry[] = [];
  const warnings: StripEntry[] = [];
  const info: StripEntry[] = [];

  for (const [index, diagnostic] of (sources.graph ?? []).entries()) {
    const entry: StripEntry = {
      // Keyed by what it points at rather than by index, so a list that gains
      // an entry above does not remount every row below it.
      id: `graph:${diagnostic.nodeId ?? diagnostic.edgeId ?? index}:${index}`,
      severity: diagnostic.severity,
      message: diagnostic.message,
      nodeId: diagnostic.nodeId,
      edgeId: diagnostic.edgeId,
    };
    (diagnostic.severity === "error" ? errors : warnings).push(entry);
  }

  if (sources.engineError) {
    errors.push({
      id: "engine:error",
      severity: "error",
      message: `Audio engine: ${sources.engineError}`,
    });
  }

  if (sources.syncError) {
    errors.push({
      id: "sync:error",
      severity: "error",
      message: `Not saved: ${sources.syncError}`,
    });
  }

  if (sources.renderError) {
    warnings.push({
      id: "render:error",
      severity: "warning",
      message: `Render: ${sources.renderError}`,
    });
  }

  for (const type of sources.unsupported ?? []) {
    warnings.push({
      id: `unsupported:${type}`,
      severity: "warning",
      message: `"${type}" is not available in this build and is silent`,
    });
  }

  // Runtime figures are last within their severity and never reorder anything
  // above them: they change every frame, and a list that reshuffles while being
  // read is one people stop reading.
  if ((sources.overruns ?? 0) > 0) {
    const count = sources.overruns!;
    warnings.push({
      id: "engine:overruns",
      severity: "warning",
      message: `${count} audio ${count === 1 ? "dropout" : "dropouts"} — the graph is too heavy for this machine`,
    });
  }

  if ((sources.load ?? 0) >= LOAD_WARNING) {
    warnings.push({
      id: "engine:load",
      severity: "warning",
      message: `Audio load ${Math.round(sources.load! * 100)}% — close to dropping out`,
    });
  }

  return [...errors, ...warnings, ...info];
}

/** The worst severity present, for a collapsed summary. */
export function worstSeverity(
  entries: readonly StripEntry[],
): StripSeverity | null {
  if (entries.some((entry) => entry.severity === "error")) return "error";
  if (entries.some((entry) => entry.severity === "warning")) return "warning";
  return entries.length > 0 ? "info" : null;
}
