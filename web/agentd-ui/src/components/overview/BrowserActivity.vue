<template>
  <button
    type="button"
    class="halo-focus text-xs text-accent"
    aria-haspopup="dialog"
    @click="panel?.showModal()"
  >
    Browser activity
  </button>
  <dialog
    ref="panel"
    aria-labelledby="browser-activity-title"
    class="m-auto max-h-[80vh] w-[min(56rem,94vw)] overflow-auto rounded-lg border border-border bg-surface p-5 text-foreground shadow-xl backdrop:bg-black/40"
  >
    <div class="flex items-center justify-between gap-3">
      <h2 id="browser-activity-title" class="text-lg font-semibold">
        Browser activity
      </h2>
      <button
        type="button"
        class="halo-focus text-sm text-accent"
        @click="panel?.close()"
      >
        Close
      </button>
    </div>
    <p class="mt-2 text-sm text-muted-foreground">
      Last {{ range }} ·
      {{
        grants == null
          ? "Grant count unavailable"
          : grants.toLocaleString() +
            " active " +
            (grants === 1 ? "grant" : "grants")
      }}
      at last refresh
    </p>
    <p v-if="!rows.length" class="mt-5 text-sm">
      No browser activity recorded in this time range.
    </p>
    <template v-else>
      <div
        role="region"
        aria-label="Browser outcomes"
        tabindex="0"
        class="halo-focus my-4 overflow-x-auto"
      >
        <table class="w-full text-left text-sm tabular-nums">
          <caption class="sr-only">
            Outcomes by browser and action in the last
            {{
              range
            }}
          </caption>
          <thead>
            <tr class="text-xs text-muted-foreground">
              <th>Browser and action</th>
              <th>Events</th>
              <th>Failed</th>
              <th>Cancelled</th>
              <th>Partial</th>
              <th>Stale</th>
              <th>P95</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="row in rows"
              :key="row.driver + row.action"
              class="border-t border-border"
            >
              <th scope="row" class="font-normal">
                {{ drivers[row.driver] }} · {{ row.action }}
              </th>
              <td>{{ row.ended.toLocaleString() }}</td>
              <td>{{ (row.failed + row.timeout).toLocaleString() }}</td>
              <td>{{ row.cancelled.toLocaleString() }}</td>
              <td>{{ row.partial.toLocaleString() }}</td>
              <td>{{ row.stale.toLocaleString() }}</td>
              <td>
                {{
                  row.p95Seconds == null
                    ? "—"
                    : row.p95Seconds.toLocaleString() + " s"
                }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="text-xs text-muted-foreground">
        Partial reads count as successes. Failures include timeouts and stale
        references. Review time is separate from execution time. Only actions
        sent to a browser count as tool calls.
      </p>
    </template>
  </dialog>
</template>
<script setup lang="ts">
import { ref } from "vue";
import type { BrowserSummary, HistoryWindow } from "@/api/diagnostics";
defineProps<{
  rows: BrowserSummary[];
  grants: number | null;
  range: HistoryWindow;
}>();
const drivers = {
  chrome: "Chrome",
  managed: "Isolated Chromium",
  safari: "Safari",
};
const panel = ref<HTMLDialogElement>();
</script>
<style scoped>
th,
td {
  white-space: nowrap;
  padding: 0.625rem 0.5rem;
}
</style>
