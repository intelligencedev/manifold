<script setup lang="ts">
import { computed } from "vue";
import type { AppActivity, HistoryWindow, HostSample } from "@/api/diagnostics";
import type { WindowReadings } from "@/lib/windowHealth";
import HostReadings from "./HostReadings.vue";

const props = defineProps<{
  readings?: WindowReadings | null;
  host?: HostSample | null;
  activity?: AppActivity;
  range: HistoryWindow;
  partial?: boolean;
  message: string;
}>();
const groups = computed(() => {
  const a = props.activity;
  if (!a) return [];
  return [
    {
      title: "Startup",
      readings: [
        ["Starts", a.starts],
        ["Ready", a.launches.success],
        ["Failed", a.launches.failed],
        ["Timed out", a.launches.timeout],
        ["Cancelled", a.launches.cancelled],
      ] as const,
    },
    {
      title: "Window",
      readings: [
        ["Show or focus", a.shows],
        ["Hide", a.hides],
        ["Second launch handoffs", a.handoffs],
        ["Tray failures", a.trayFailures],
      ] as const,
    },
    {
      title: "System",
      readings: [
        ["Sleep", a.sleeps],
        ["Wake", a.wakes],
        ["Shutdown requests", a.shutdownsStarted],
      ] as const,
    },
  ];
});
function seconds(value: number | null) {
  return value == null
    ? "Unavailable"
    : value.toLocaleString(undefined, { maximumFractionDigits: 3 }) + " s";
}
</script>
<template>
  <section
    aria-label="App activity"
    class="halo-surface h-full overflow-auto p-4 text-sm"
  >
    <div class="flex flex-wrap items-baseline justify-between gap-2">
      <h2 class="text-base font-semibold">App activity · {{ range }}</h2>
      <span v-if="partial" class="text-muted-foreground">Partial history</span>
    </div>
    <p v-if="!activity" class="mt-3 text-muted-foreground">
      {{ message || "No app activity recorded for this period." }}
    </p>
    <template v-else>
      <div
        class="mt-4 flex flex-wrap items-baseline gap-x-6 gap-y-2 tabular-nums"
      >
        <h3 class="font-medium">Time until ready</h3>
        <span
          >Median
          <strong>{{ seconds(activity.startup.medianSeconds) }}</strong></span
        >
        <span
          >95th percentile
          <strong>{{ seconds(activity.startup.p95Seconds) }}</strong></span
        >
        <span class="text-muted-foreground"
          >{{ activity.startup.samples.toLocaleString() }} startup
          {{ activity.startup.samples === 1 ? "sample" : "samples" }}</span
        >
      </div>
      <div class="readings mt-5 grid gap-5">
        <div v-for="group in groups" :key="group.title">
          <h3 class="mb-1 font-semibold">{{ group.title }}</h3>
          <dl>
            <div
              v-for="[label, value] in group.readings"
              :key="label"
              class="flex justify-between gap-2 border-t border-border/60 py-1.5"
            >
              <dt class="text-muted-foreground">{{ label }}</dt>
              <dd class="font-medium tabular-nums">
                {{ value.toLocaleString() }}
              </dd>
            </div>
          </dl>
        </div>
      </div>
      <p class="mt-4 max-w-prose text-xs leading-relaxed text-muted-foreground">
        Only successful startups contribute to timing. Starts and outcomes can
        fall in different periods. Shutdown requests count when the app begins
        closing.
      </p>
    </template>
    <HostReadings v-if="host" :host="host" />
    <section
      v-if="readings"
      aria-label="Window performance"
      class="mt-4 border-t border-border/60 pt-3"
    >
      <h3 class="font-semibold">Since this window opened</h3>
      <dl class="mt-2 grid grid-cols-2 gap-3 tabular-nums lg:grid-cols-4">
        <div>
          <dt class="text-muted-foreground">Reported UI errors</dt>
          <dd>{{ readings.errors.toLocaleString() }}</dd>
        </div>
        <div>
          <dt class="text-muted-foreground">Blocked frames</dt>
          <dd>
            {{ readings.blockedFrames?.toLocaleString() ?? "Unavailable" }}
          </dd>
        </div>
        <div>
          <dt class="text-muted-foreground">Stream setup calls</dt>
          <dd v-if="readings.lookups">
            {{ readings.failedLookups.toLocaleString() }} of
            {{ readings.lookups.toLocaleString() }} failed
          </dd>
          <dd v-else>No calls</dd>
        </div>
        <div>
          <dt class="text-muted-foreground">Last native lookup</dt>
          <dd>
            {{
              readings.lastLookupMs === null
                ? "Unavailable"
                : readings.lastLookupMs.toFixed(2) + " ms"
            }}
          </dd>
        </div>
      </dl>
      <p class="mt-2 text-xs text-muted-foreground">
        Counts visible frames with blocking work up to two seconds. Stream
        timing covers the native settings lookup and excludes network time.
      </p>
    </section>
  </section>
</template>
<style scoped>
.readings {
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 13rem), 1fr));
}
</style>
