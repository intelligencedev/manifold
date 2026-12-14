<script setup lang="ts">
import type { HostSample } from "@/api/diagnostics";

defineProps<{ host: HostSample }>();

function bytes(count: number | null) {
  if (count === null) return "Unavailable";
  if (count < 1024) return `${count} B`;
  if (count < 2 ** 20) return `${(count / 1024).toFixed(1)} KiB`;
  if (count < 2 ** 30) return `${(count / 2 ** 20).toFixed(1)} MiB`;
  return `${(count / 2 ** 30).toFixed(1)} GiB`;
}

function pause(seconds: number | null) {
  if (seconds === null) return "Unavailable";
  if (seconds > 0 && seconds < 0.000001) return "<0.001 ms";
  return `${(seconds * 1000).toFixed(3)} ms`;
}
</script>

<template>
  <section
    aria-label="Current resources"
    class="mt-4 border-t border-border/60 pt-3"
  >
    <div class="flex flex-wrap items-baseline justify-between gap-2">
      <h3 class="font-semibold">Current resources</h3>
      <time :datetime="host.sampledAt" class="text-xs text-muted-foreground">
        Sampled {{ new Date(host.sampledAt).toLocaleString() }}
      </time>
    </div>
    <dl
      class="mt-2 grid grid-cols-2 gap-3 tabular-nums sm:grid-cols-3 lg:grid-cols-5"
    >
      <div>
        <dt class="text-muted-foreground">Process memory</dt>
        <dd class="font-medium">{{ bytes(host.residentBytes) }}</dd>
      </div>
      <div>
        <dt class="text-muted-foreground">Go heap</dt>
        <dd class="font-medium">{{ bytes(host.heapBytes) }}</dd>
      </div>
      <div>
        <dt class="text-muted-foreground">Goroutines</dt>
        <dd class="font-medium">{{ host.goroutines.toLocaleString() }}</dd>
      </div>
      <div>
        <dt class="text-muted-foreground">Last GC pause</dt>
        <dd class="font-medium">{{ pause(host.lastGCPauseSeconds) }}</dd>
      </div>
      <div>
        <dt class="text-muted-foreground">Profile space left</dt>
        <dd class="font-medium">{{ bytes(host.profileFreeBytes) }}</dd>
      </div>
    </dl>
  </section>
</template>
