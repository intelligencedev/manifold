<template>
  <aside
    class="flex w-40 shrink-0 flex-col gap-2 overflow-y-auto border-r border-border bg-surface-muted p-2"
    aria-label="Node palette"
  >
    <section v-for="group in palette" :key="group.category">
      <h3
        class="mb-1 font-mono text-[10px] uppercase tracking-wide text-faint-foreground"
      >
        {{ group.category }}
      </h3>
      <ul class="flex flex-col gap-1">
        <li v-for="item in group.items" :key="item.type">
          <!-- Draggable and clickable both. Dragging places a node where the
               user points; clicking is the keyboard- and touch-reachable path
               to the same thing, and costs one line to support. -->
          <button
            type="button"
            draggable="true"
            class="w-full rounded-1 border border-border bg-surface px-1.5 py-1 text-left text-[11px] text-foreground transition-colors hover:border-ring focus:outline-none focus:ring-1 focus:ring-ring"
            :data-node-type="item.type"
            :title="item.type"
            @dragstart="onDragStart($event, item.type)"
            @click="emit('add', item.type)"
          >
            {{ item.title }}
          </button>
        </li>
      </ul>
    </section>
  </aside>
</template>

<script setup lang="ts">
// The source of new nodes. It knows the drag MIME type and nothing else; the
// canvas decides where a drop lands and the store decides what it means.
import { NODE_DRAG_TYPE } from "@/lib/studio/graph/dragType";

defineProps<{
  palette: Array<{
    category: string;
    items: Array<{ type: string; title: string }>;
  }>;
}>();
const emit = defineEmits<{ add: [string] }>();

function onDragStart(event: DragEvent, type: string): void {
  if (!event.dataTransfer) return;
  event.dataTransfer.setData(NODE_DRAG_TYPE, type);
  event.dataTransfer.effectAllowed = "copy";
}
</script>
