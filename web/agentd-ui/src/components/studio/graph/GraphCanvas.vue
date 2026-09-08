<template>
  <div class="flex h-full min-h-0">
    <NodePalette :palette="view.palette.value" @add="addAtCentre" />

    <div class="flex min-h-0 min-w-0 flex-1 flex-col">
      <div ref="wrapper" class="relative min-h-0 min-w-0 flex-1">
        <MContextMenu
          label="Canvas actions"
          :items="menuItems"
          @select="onMenuSelect"
        >
          <VueFlow
            :nodes="view.flow.value.nodes"
            :edges="styledEdges"
            :node-types="nodeTypes"
            :nodes-draggable="!view.locked.value"
            :is-valid-connection="view.isValidConnection"
            fit-view-on-init
            @connect="onConnect"
            @node-drag-stop="onDragStop"
            @nodes-change="onNodesChange"
            @edges-change="onEdgesChange"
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
        </MContextMenu>
      </div>

      <DiagnosticsStrip :sources="diagnosticSources" @select="onDiagnostic" />
    </div>
  </div>
</template>

<script setup lang="ts">
// The graph canvas. It owns pointer mechanics — where a drop landed, what is
// selected, which keys do what — and nothing about what the graph means. Every
// change leaves through the view store as an operation batch, so a drag on this
// canvas is indistinguishable from an edit an agent made.
import { Panel, VueFlow, useVueFlow } from "@vue-flow/core";
import type { NodeChange, EdgeChange } from "@vue-flow/core";
import { Background } from "@vue-flow/background";
import { computed, onBeforeUnmount, onMounted, ref } from "vue";

import DiagnosticsStrip from "@/components/studio/graph/DiagnosticsStrip.vue";
import GraphGroupNode from "@/components/studio/graph/GraphGroupNode.vue";
import GraphNode from "@/components/studio/graph/GraphNode.vue";
import NodePalette from "@/components/studio/graph/NodePalette.vue";
import MContextMenu from "@/components/ui/MContextMenu.vue";
import MIconButton from "@/components/ui/MIconButton.vue";
import { NODE_DRAG_TYPE, portColorToken } from "@/lib/studio/graph";
import type { StripEntry, DiagnosticSources } from "@/lib/studio/graph";
import type { StudioGraphView } from "@/stores/studio/studioGraphView";

const props = withDefaults(
  defineProps<{
    view: StudioGraphView;
    runtime?: Partial<DiagnosticSources>;
  }>(),
  { runtime: () => ({}) },
);
const view = props.view;

/**
 * The strip's inputs.
 *
 * Graph problems come from the view; engine and sync problems are passed in,
 * because the canvas has no business reaching into the audio engine to ask how
 * it is doing.
 */
const diagnosticSources = computed<DiagnosticSources>(() => ({
  ...props.runtime,
  graph: view.diagnostics.value,
}));

function onDiagnostic(entry: StripEntry): void {
  view.reveal(entry);
  // Bring it into view as well as selecting it: a diagnostic about a node
  // three screens away is not actionable if clicking it only changes state.
  if (entry.nodeId) void fitView({ nodes: [entry.nodeId], duration: 200 });
}

const menuItems = computed(() => [
  {
    id: "duplicate",
    label: "Duplicate",
    disabled: view.selection.value.length === 0,
  },
  { id: "copy", label: "Copy", disabled: view.selection.value.length === 0 },
  { id: "paste", label: "Paste", disabled: !view.hasClipboard.value },
  {
    id: "delete",
    label: "Delete",
    danger: true,
    separatorBefore: true,
    disabled:
      view.selection.value.length === 0 &&
      view.selectedEdges.value.length === 0,
  },
  { id: "layout", label: "Auto layout", separatorBefore: true },
  { id: "fit", label: "Fit view" },
]);

function onMenuSelect(id: string): void {
  switch (id) {
    case "duplicate":
      view.duplicate();
      break;
    case "copy":
      view.copy();
      break;
    case "paste":
      view.paste();
      break;
    case "delete":
      view.deleteSelection();
      break;
    case "layout":
      view.autoLayout("LR");
      break;
    case "fit":
      void fitView();
      break;
  }
}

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

function onNodesChange(changes: NodeChange[]): void {
  // Vue Flow reports selection as node/edge change batches. It does not emit
  // selection-change. Track-group decorations are not part of the selection:
  // a group can be dragged, but it is not a node the inspector can show.
  const selected = new Set(view.selection.value);
  // Measured card sizes travel the same way. They feed the track groups, which
  // are sized from their members and cannot know a card's height otherwise.
  const measured: Array<{ id: string; w: number; h: number }> = [];

  for (const change of changes) {
    if (change.type === "select") {
      if (change.id.startsWith("track:")) continue;
      if (change.selected) selected.add(change.id);
      else selected.delete(change.id);
    } else if (change.type === "dimensions" && change.dimensions) {
      if (change.id.startsWith("track:")) continue;
      measured.push({
        id: change.id,
        w: change.dimensions.width,
        h: change.dimensions.height,
      });
    }
  }

  view.selection.value = [...selected];
  if (measured.length > 0) view.setNodeSizes(measured);
}

function onEdgesChange(changes: EdgeChange[]): void {
  const selected = new Set(view.selectedEdges.value);
  for (const change of changes) {
    if (change.type !== "select") continue;
    if (change.selected) selected.add(change.id);
    else selected.delete(change.id);
  }
  view.selectedEdges.value = [...selected];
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
  } else if (accel && event.key === "a") {
    event.preventDefault();
    view.selectAll();
  } else if (event.key === "Tab") {
    // Walks the signal chain. A canvas reachable only by pointer is one a
    // keyboard user cannot use at all.
    event.preventDefault();
    view.selectRelative(event.shiftKey ? "previous" : "next");
  } else if (event.key === "Escape") {
    view.selection.value = [];
    view.selectedEdges.value = [];
  }
}

onMounted(() => window.addEventListener("keydown", onKeyDown));
onBeforeUnmount(() => window.removeEventListener("keydown", onKeyDown));
</script>
