import type { DiagnosticEvent } from "@/api/diagnostics";
export function reason(event: DiagnosticEvent) {
  return event.error_code?.replaceAll("_", " ") ?? "—";
}
export function elapsed(ms?: number) {
  if (ms == null || !Number.isFinite(ms) || ms < 0) return "—";
  if (ms > 0 && ms < 10)
    return ms.toLocaleString(undefined, { maximumFractionDigits: 3 }) + " ms";
  return (ms / 1000).toFixed(2) + " s";
}
