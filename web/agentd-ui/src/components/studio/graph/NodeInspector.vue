<template>
  <div v-if="!inspection" class="p-3 text-xs text-subtle-foreground">
    {{
      selectionCount > 1
        ? `${selectionCount} nodes selected`
        : "Nothing selected"
    }}
  </div>

  <div v-else class="flex flex-col gap-3 p-3">
    <header class="flex items-center gap-2">
      <span class="font-mono text-[10px] uppercase text-faint-foreground">{{
        inspection.category
      }}</span>
      <h2 class="truncate text-sm font-medium text-foreground">
        {{ inspection.title }}
      </h2>
      <MIconButton
        v-if="!inspection.unknown"
        class="ml-auto"
        :aria-label="inspection.bypass ? 'Enable node' : 'Bypass node'"
        :aria-pressed="inspection.bypass"
        @click="view.setBypass(inspection.nodeId, !inspection.bypass)"
      >
        <span
          aria-hidden="true"
          class="font-mono text-xs"
          :class="inspection.bypass ? 'text-warning' : ''"
          >⏻</span
        >
      </MIconButton>
    </header>

    <p
      v-if="inspection.unknown"
      class="text-[11px] leading-relaxed text-warning"
    >
      This build cannot load <code>{{ inspection.type }}</code
      >, so there is nothing to edit. The node is kept in the project and will
      work again in a build that has it.
    </p>

    <template v-else>
      <div v-if="inspection.options.length" class="flex flex-col gap-2">
        <label
          v-for="option in inspection.options"
          :key="option.spec.name"
          class="flex flex-col gap-0.5"
        >
          <span class="text-[11px] text-muted-foreground">{{
            option.spec.name.replace("_", " ")
          }}</span>
          <select
            class="data rounded-1 border border-input bg-surface px-1 py-0.5 text-xs text-foreground focus:outline-none focus:ring-1 focus:ring-ring"
            :value="option.value"
            @change="onOption(option.spec.name, $event)"
          >
            <option
              v-for="choice in option.spec.choices"
              :key="choice.value"
              :value="choice.value"
            >
              {{ choice.label }}
            </option>
          </select>
        </label>
      </div>

      <div v-if="inspection.params.length" class="flex flex-col gap-2.5">
        <ParamWidget
          v-for="row in inspection.params"
          :key="row.spec.name"
          :row="row"
          @change="onParam(row.spec.name, $event)"
          @reset="onParam(row.spec.name, row.spec.default)"
          @amount="view.setModulationAmount"
          @unmodulate="view.removeEdges([$event])"
        />
      </div>

      <p
        v-if="!inspection.params.length && !inspection.options.length"
        class="text-[11px] text-subtle-foreground"
      >
        This node has nothing to configure.
      </p>
    </template>
  </div>
</template>

<script setup lang="ts">
// The inspector for whatever is selected on the canvas.
//
// Entirely manifest-driven: it renders the parameters and options a node type
// declares, so a new node type gets a working panel without this file changing.
// Every edit goes out as `graph.node.set_params`, which is why undo, autosave
// and multi-client sync work here without the panel knowing they exist.
import { computed } from "vue";

import ParamWidget from "@/components/studio/graph/ParamWidget.vue";
import MIconButton from "@/components/ui/MIconButton.vue";
import { inspect } from "@/lib/studio/graph/inspector";
import type { StudioGraphView } from "@/stores/studio/studioGraphView";
import type { StudioProject } from "@/types/studio";

const props = defineProps<{
  view: StudioGraphView;
  doc: StudioProject | null;
}>();

const selectionCount = computed(() => props.view.selection.value.length);

/**
 * The single selected node, or nothing.
 *
 * Multi-select shows a count rather than the first node's controls: editing one
 * node's gain because it happened to be selected first is a surprise, and
 * editing all of them is a different feature (Phase 6) with its own rules about
 * what "the same value" means.
 */
const inspection = computed(() => {
  if (!props.doc || selectionCount.value !== 1) return null;
  return inspect(props.doc, props.view.selection.value[0]);
});

function onParam(name: string, value: number): void {
  const id = inspection.value?.nodeId;
  if (!id) return;
  // Coalesced per parameter, so dragging a fader is one undo step rather than
  // one per pointer move.
  props.view.setParams(id, { [name]: value }, `param-${id}-${name}`);
}

function onOption(name: string, event: Event): void {
  const id = inspection.value?.nodeId;
  if (!id) return;
  props.view.setParams(id, {
    [name]: (event.target as HTMLSelectElement).value,
  });
}
</script>
