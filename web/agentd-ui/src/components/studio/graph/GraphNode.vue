<template>
  <div
    class="min-w-[11rem] rounded-2 border bg-surface shadow-sm transition-colors"
    :class="[
      selected ? 'border-ring ring-1 ring-ring' : 'border-border',
      data.bypass ? 'opacity-50' : '',
      data.unknown ? 'border-dashed border-warning' : '',
    ]"
    :data-node-type="data.manifest?.type ?? 'unknown'"
  >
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

    <!-- Inputs down the left, outputs down the right, one labelled row per
         port, so a patch reads left to right and every socket says what it
         takes. A handle sits on its own row rather than being spread along
         the card's edge by percentage: the row is what makes the label and
         the socket the same target. -->
    <div v-if="hasPorts" class="flex justify-between gap-3 py-1">
      <ul class="flex min-w-0 flex-col" aria-label="Inputs">
        <li
          v-for="port in data.inputs"
          :key="`in-${port.name}`"
          class="studio-port studio-port--in"
          :title="`${port.name} (${port.kind})`"
        >
          <Handle
            :id="port.name"
            type="target"
            :position="Position.Left"
            :style="handleStyle(port.kind)"
          />
          <span class="studio-port__label">{{ port.name }}</span>
        </li>
        <!-- Parameters are inputs too: anything a signal can modulate takes a
             wire. Listed after the declared ports and marked as modulation, so
             "cutoff" is not mistaken for something audio flows through. -->
        <li
          v-for="param in data.params"
          :key="`param-${param.name}`"
          class="studio-port studio-port--in studio-port--param"
          :title="`${param.name} (modulation)`"
        >
          <Handle
            :id="param.handle"
            type="target"
            :position="Position.Left"
            :style="handleStyle('control', true)"
          />
          <span class="studio-port__label">{{ param.name }}</span>
        </li>
      </ul>
      <ul class="flex min-w-0 flex-col" aria-label="Outputs">
        <li
          v-for="port in data.outputs"
          :key="`out-${port.name}`"
          class="studio-port studio-port--out"
          :title="`${port.name} (${port.kind})`"
        >
          <span class="studio-port__label">{{ port.name }}</span>
          <Handle
            :id="port.name"
            type="source"
            :position="Position.Right"
            :style="handleStyle(port.kind)"
          />
        </li>
      </ul>
    </div>
  </div>
</template>

<script setup lang="ts">
// One node on the canvas. Deliberately dumb: it renders what the projection
// handed it and emits intent, so the same card works for a realtime node, a
// job-realm node and a type this build has never heard of.
import { Handle, Position } from "@vue-flow/core";
import { computed } from "vue";

import { portColorToken } from "@/lib/studio/graph";
import type { PortKind } from "@/lib/studio/engine/nodes";
import type { FlowNodeData } from "@/lib/studio/graph/projection";

const props = defineProps<{ data: FlowNodeData; selected?: boolean }>();
const emit = defineEmits<{ bypass: [boolean] }>();

const hasPorts = computed(
  () =>
    props.data.inputs.length +
      props.data.outputs.length +
      props.data.params.length >
    0,
);

/**
 * A socket, coloured by what it carries.
 *
 * A parameter socket is hollow. It takes the same control-coloured wire as a
 * declared control port, but it is a place a signal *acts on* rather than one
 * it flows into, and the two should not look identical.
 */
function handleStyle(kind: PortKind, param = false): Record<string, string> {
  const color = `rgb(var(${portColorToken(kind)}))`;
  return {
    width: "9px",
    height: "9px",
    background: param ? "rgb(var(--color-surface))" : color,
    border: `${param ? "2px" : "1px"} solid ${param ? color : "rgb(var(--color-surface))"}`,
  };
}
</script>

<style scoped>
/*
 * A port row is the handle's positioning context. Vue Flow places a handle
 * absolutely at the row's edge, so a row that reaches the card's edge puts the
 * socket on the border where a wire expects to meet it.
 */
.studio-port {
  position: relative;
  display: flex;
  align-items: center;
  min-height: 18px;
  font-size: 10px;
  line-height: 1;
  color: rgb(var(--color-muted-foreground));
}
.studio-port--in {
  padding-left: 10px;
}
.studio-port--out {
  justify-content: flex-end;
  padding-right: 10px;
  text-align: right;
}
.studio-port--param .studio-port__label {
  color: rgb(var(--color-faint-foreground));
  font-style: italic;
}
.studio-port__label {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
</style>
