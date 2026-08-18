<template>
  <div class="flex h-full min-h-0">
    <NodePalette :palette="view.palette.value" @add="addAtCentre" />

    <div ref="wrapper" class="relative min-w-0 flex-1">
      <VueFlow
        :nodes="view.flow.value.nodes"
        :edges="styledEdges"
        :node-types="nodeTypes"
        :nodes-draggable="!view.locked.value"
        :is-valid-connection="view.isValidConnection"
        fit-view-on-init
        @connect="onConnect"
        @node-drag-stop="onDragStop"
        @selection-change="onSelectionChange"
        @edge-double-click="onEdgeDoubleClick"
        @dragover="onDragOver"
        @drop="onDrop"
      >
        <Background
          variant="dots"
          :gap="20"
          :size="1.4"
          color="rgb(var(--color-subtle-foreground) / 0.45)"
        />

        <template #node-studioNode="nodeProps">
          <GraphNode
            :data="nodeProps.data"
            :selected="nodeProps.selected"
            @bypass="view.setBypass(nodeProps.id, $event)"
          />
        </template>
        <template #node-studioGroup="nodeProps">
          <GraphGroupNode :data="nodeProps.data" />
        </template>

        <Panel position="top-left">
          <div
            class="flex items-center gap-1 rounded-2 border border-border bg-surface p-1"
          >
            <MIconButton
              aria-label="Auto layout"
              @click="view.autoLayout('LR')"
            >
              <span aria-hidden="true" class="font-mono text-xs">⇥</span>
            </MIconButton>
            <MIconButton aria-label="Fit view" @click="fitView()">
              <span aria-hidden="true" class="font-mono text-xs">⤢</span>
            </MIconButton>
            <MIconButton
              aria-label="Lock canvas"
              :aria-pressed="view.locked.value"
              @click="view.locked.value = !view.locked.value"
            >
              <span
                aria-hidden="true"
                class="font-mono text-xs"
                :class="view.locked.value ? 'text-warning' : ''"
                >{{ view.locked.value ? "🔒" : "🔓" }}</span
              >
            </MIconButton>
          </div>
        </Panel>

        <!-- A refused wire has to say why. A connection that springs back with
             no explanation is the most frustrating thing a node editor does. -->
        <Panel v-if="view.lastRefusal.value" position="top-right">
          <p
            role="status"
            class="max-w-xs rounded-2 border border-danger bg-surface px-2 py-1 text-[11px] text-danger"
          >
            {{ view.lastRefusal.value }}
          </p>
        </Panel>
      </VueFlow>
    </div>
  </div>
</template>

<script setup lang="ts">
// The graph canvas. It owns pointer mechanics — where a drop landed, what is
// selected, which keys do what — and nothing about what the graph means. Every
// change leaves through the view store as an operation batch, so a drag on this
// canvas is indistinguishable from an edit an agent made.
import { Panel, VueFlow, useVueFlow } from "@vue-flow/core";
import { Background } from "@vue-flow/background";
import { computed, onBeforeUnmount, onMounted, ref } from "vue";

import GraphGroupNode from "@/components/studio/graph/GraphGroupNode.vue";
import GraphNode from "@/components/studio/graph/GraphNode.vue";
import NodePalette from "@/components/studio/graph/NodePalette.vue";
import MIconButton from "@/components/ui/MIconButton.vue";
import { NODE_DRAG_TYPE, portColorToken } from "@/lib/studio/graph";
import type { StudioGraphView } from "@/stores/studio/studioGraphView";

const props = defineProps<{ view: StudioGraphView }>();
const view = props.view;

const wrapper = ref<HTMLElement | null>(null);
const { project, fitView } = useVueFlow();

// Registered by name so the templates above bind; Vue Flow needs the keys to
// exist even though the slots do the rendering.
const nodeTypes = { studioNode: "studioNode", studioGroup: "studioGroup" };

/**
 * Edges, coloured by what they carry.
 *
 * Modulation is drawn dashed and in the control colour, because a modulation
 * wire and a signal wire look identical otherwise and mean entirely different
 * things — one is heard, the other shapes what is heard.
 */
const styledEdges = computed(() =>
  view.flow.value.edges.map((edge) => ({
    ...edge,
    animated: edge.data.modulation,
    style: {
      stroke: `rgb(var(${portColorToken(edge.data.modulation ? "control" : "audio")}))`,
      strokeWidth: 1.5,
      strokeDasharray: edge.data.modulation ? "4 3" : undefined,
    },
  })),
);

function onConnect(connection: Parameters<typeof view.connect>[0]): void {
  view.connect(connection);
}

function onDragStop(event: {
  nodes: Array<{ id: string; position: { x: number; y: number } }>;
}): void {
  view.moveNodes(
    event.nodes.map((node) => ({ id: node.id, position: node.position })),
  );
}

function onSelectionChange(event: {
  nodes: Array<{ id: string }>;
  edges: Array<{ id: string }>;
}): void {
  // Group nodes are selectable but are not graph nodes; letting one into the
  // selection would send a delete for a node id that does not exist.
  view.selection.value = event.nodes
    .map((node) => node.id)
    .filter((id) => !id.startsWith("track:"));
  view.selectedEdges.value = event.edges.map((edge) => edge.id);
}

function onEdgeDoubleClick(event: { edge: { id: string } }): void {
  view.removeEdges([event.edge.id]);
}

function onDragOver(event: DragEvent): void {
  if (!event.dataTransfer?.types.includes(NODE_DRAG_TYPE)) return;
  // Only preventDefault for our own drags, so a file dropped on the window is
  // still handled by whatever handles files.
  event.preventDefault();
  event.dataTransfer.dropEffect = "copy";
}

function onDrop(event: DragEvent): void {
  if (!event.dataTransfer?.types.includes(NODE_DRAG_TYPE)) return;
  event.preventDefault();
  const type = event.dataTransfer.getData(NODE_DRAG_TYPE);
  if (!type || !wrapper.value) return;

  const bounds = wrapper.value.getBoundingClientRect();
  // Screen coordinates to canvas coordinates: without this a node dropped
  // while the canvas is panned or zoomed lands somewhere else entirely.
  view.addNode(
    type,
    project({ x: event.clientX - bounds.left, y: event.clientY - bounds.top }),
  );
}

/** Click-to-add from the palette, which needs a position of its own. */
function addAtCentre(type: string): void {
  const bounds = wrapper.value?.getBoundingClientRect();
  const at = bounds
    ? project({ x: bounds.width / 2, y: bounds.height / 2 })
    : { x: 0, y: 0 };
  view.addNode(type, at);
}

function onKeyDown(event: KeyboardEvent): void {
  // Ignore keys aimed at a text field, or typing a node's name would delete it.
  const target = event.target as HTMLElement | null;
  if (
    target &&
    (target.isContentEditable ||
      ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName))
  ) {
    return;
  }

  const accel = event.metaKey || event.ctrlKey;
  if (event.key === "Delete" || event.key === "Backspace") {
    event.preventDefault();
    view.deleteSelection();
  } else if (accel && event.key === "c") {
    view.copy();
  } else if (accel && event.key === "v") {
    view.paste();
  } else if (accel && event.key === "d") {
    event.preventDefault();
    view.duplicate();
  }
}

onMounted(() => window.addEventListener("keydown", onKeyDown));
onBeforeUnmount(() => window.removeEventListener("keydown", onKeyDown));
</script>
