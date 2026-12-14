import { nextTick } from "vue";
import { apiClient } from "@/api/clientCore";

// One timer per user submission. A reconnect continues the original clock.
// Reopening an old conversation never creates a new timer.
export function responseTiming(assistantId: string, current: () => boolean) {
  const start = performance.now();
  let pending = false;
  let done = false;
  return (run: string, mode: "streamed" | "nonstream") => {
    if (!run || done || pending || document.hidden || !current()) return;
    pending = true;
    void nextTick(() => {
      requestAnimationFrame(() =>
        requestAnimationFrame(() => {
          pending = false;
          if (done || document.hidden || !current()) return;
          const element = document.querySelector(
            '[data-response-id="' + CSS.escape(assistantId) + '"]',
          );
          if (!element?.textContent?.trim()) return;
          done = true;
          const milliseconds = Math.round(performance.now() - start);
          void apiClient
            .post("/diagnostics/visible", { run, mode, milliseconds })
            .catch(() => undefined);
        }),
      );
    });
  };
}
