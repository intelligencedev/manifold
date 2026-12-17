import type { DiagnosticEvent, RequestEstimates } from "@/api/diagnostics";
export function reason(event: DiagnosticEvent) {
  return event.error_code?.replaceAll("_", " ") ?? "—";
}
export function elapsed(ms?: number) {
  if (ms == null || !Number.isFinite(ms) || ms < 0) return "—";
  if (ms > 0 && ms < 10)
    return ms.toLocaleString(undefined, { maximumFractionDigits: 3 }) + " ms";
  return (ms / 1000).toFixed(2) + " s";
}

const costFormat = new Intl.NumberFormat(undefined, {
  maximumSignificantDigits: 4,
});
/** Labels a frozen per-attempt estimate. Missing price is not free. */
export function cost(event: DiagnosticEvent) {
  if (event.estimated_cost == null || !event.cost_currency) return "Not priced";
  return (
    "Estimated " +
    event.cost_currency +
    " " +
    costFormat.format(event.estimated_cost)
  );
}
const parts: [keyof RequestEstimates, string][] = [
  ["tool_schemas", "Tool definitions"],
  ["tool_arguments", "Tool call arguments"],
  ["fresh_tool_results", "New tool results"],
  ["replayed_tool_results", "Earlier tool results"],
  ["images", "Images"],
];
/** Parts that are included in the request. Savings are reported apart. */
export function estimateParts(estimate: RequestEstimates) {
  return parts.map(([key, label]) => ({ label, tokens: estimate[key] }));
}
