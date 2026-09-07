<template>
  <div
    class="h-full w-full rounded-2 border border-dashed border-border bg-surface-muted/40"
  >
    <header class="flex items-center gap-1.5 px-2 py-1">
      <span
        class="h-2 w-2 shrink-0 rounded-full"
        :style="{ background: data.track.color || 'rgb(var(--color-live))' }"
        aria-hidden="true"
      />
      <span class="truncate text-[11px] font-medium text-muted-foreground">{{
        data.track.name
      }}</span>
      <span class="ml-auto font-mono text-[10px] text-faint-foreground">{{
        data.memberCount
      }}</span>
    </header>
  </div>
</template>

<script setup lang="ts">
// A track, drawn as the box its nodes live in. It has no handles of its own:
// a track is a grouping of nodes, not a node, and giving it ports would invent
// a signal path the document cannot express.
import type { FlowGroupData } from "@/lib/studio/graph/projection";

defineProps<{ data: FlowGroupData }>();
</script>
