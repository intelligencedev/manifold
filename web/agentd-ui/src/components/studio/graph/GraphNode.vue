<template>
  <div
    class="min-w-[9rem] rounded-2 border bg-surface shadow-sm transition-colors"
    :class="[
      selected ? 'border-ring ring-1 ring-ring' : 'border-border',
      data.bypass ? 'opacity-50' : '',
      data.unknown ? 'border-dashed border-warning' : '',
    ]"
    :data-node-type="data.manifest?.type ?? 'unknown'"
  >
    <!-- Inputs on the left, outputs on the right: signal flows the way the
         auto-layout arranges it, so a patch reads left to right. -->
    <Handle
      v-for="(port, index) in data.inputs"
      :key="`in-${port.name}`"
      :id="port.name"
      type="target"
      :position="Position.Left"
      :style="handleStyle(port, index, data.inputs.length)"
      :title="`${port.name} (${port.kind})`"
    />
    <Handle
      v-for="(port, index) in data.outputs"
      :key="`out-${port.name}`"
      :id="port.name"
      type="source"
      :position="Position.Right"
      :style="handleStyle(port, index, data.outputs.length)"
      :title="`${port.name} (${port.kind})`"
    />

    <header
      class="flex items-center gap-1.5 rounded-t-2 border-b border-border px-2 py-1"
    >
      <span
        class="font-mono text-[10px] uppercase text-faint-foreground"
        aria-hidden="true"
        >{{ data.category }}</span
      >
      <span class="truncate text-xs font-medium text-foreground">{{
        data.title
      }}</span>
      <button
        v-if="!data.unknown"
        type="button"
        class="ml-auto rounded-1 px-1 font-mono text-[10px] transition-colors"
        :class="
          data.bypass
            ? 'bg-warning/20 text-warning'
            : 'text-faint-foreground hover:text-foreground'
        "
        :aria-label="data.bypass ? 'Enable node' : 'Bypass node'"
        :aria-pressed="data.bypass"
        @click.stop="emit('bypass', !data.bypass)"
      >
        ⏻
      </button>
    </header>

    <!-- A node this build cannot construct still draws, so it can be seen and
         deleted. Hiding it would leave the user editing around something
         invisible. -->
    <p
      v-if="data.unknown"
      class="px-2 py-1 text-[10px] leading-tight text-warning"
    >
      Not available in this build
    </p>
    <p
      v-else-if="data.realm === 'job'"
      class="px-2 py-1 text-[10px] leading-tight text-muted-foreground"
    >
      Runs offline
    </p>
    <div v-else class="px-2 py-1 text-[10px] text-faint-foreground">
      {{ data.inputs.length }} in · {{ data.outputs.length }} out
    </div>
  </div>
</template>

<script setup lang="ts">
// One node on the canvas. Deliberately dumb: it renders what the projection
// handed it and emits intent, so the same card works for a realtime node, a
// job-realm node and a type this build has never heard of.
import { Handle, Position } from "@vue-flow/core";

import { portColorToken } from "@/lib/studio/graph";
import type { PortSpec } from "@/lib/studio/engine/nodes";
import type { FlowNodeData } from "@/lib/studio/graph/projection";

defineProps<{ data: FlowNodeData; selected?: boolean }>();
const emit = defineEmits<{ bypass: [boolean] }>();

/**
 * Spreads handles evenly down the node's edge.
 *
 * Vue Flow stacks handles at the midpoint otherwise, so a node with three
 * inputs offers one target the user can actually hit.
 */
function handleStyle(
  port: PortSpec,
  index: number,
  count: number,
): Record<string, string> {
  return {
    top: `${((index + 1) / (count + 1)) * 100}%`,
    background: `rgb(var(${portColorToken(port.kind)}))`,
    width: "8px",
    height: "8px",
    border: "1px solid rgb(var(--color-surface))",
  };
}
</script>
