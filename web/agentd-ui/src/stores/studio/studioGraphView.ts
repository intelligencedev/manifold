import { computed, ref, type Ref } from "vue";

import {
  addTrackOps,
  armTrackOps,
  autoLayoutOps,
  canConnect,
  connectionToEdge,
  copySelection,
  duplicateOps,
  moveOps,
  newEdgeId,
  newNodeId,
  pasteOps,
  project,
  removeTrackOps,
  updateTrackOps,
  validateGraph,
  type Clipboard,
  type Diagnostic,
  type NodeSizes,
} from "@/lib/studio/graph";
import { allNodeDefinitions } from "@/lib/studio/engine/nodes";
import {
  GRAPH_EDGE_ADD,
  GRAPH_EDGE_REMOVE,
  GRAPH_NODE_ADD,
  GRAPH_NODE_REMOVE,
  GRAPH_NODE_SET_BYPASS,
  GRAPH_NODE_SET_PARAMS,
  CANVAS_NODE_CLEAR,
  CANVAS_NODE_MOVE,
  type Op,
} from "@/lib/studio/model";
import type { StudioProject } from "@/types/studio";

/**
 * The canvas's own state, and the edits it makes.
 *
 * Everything that belongs to *looking at* the graph lives here — selection,
 * what the last refusal said, whether the canvas is locked. Everything that
 * changes the graph goes out as operations through the caller's `edit`, the
 * same path an agent or another client uses, so undo and sync work without the
 * canvas knowing they exist.
 *
 * The store deliberately holds no copy of the graph. `project()` derives the
 * Vue Flow arrays from the document on demand, so there is exactly one graph
 * and the canvas cannot show something the engine is not playing.
 */

export interface StudioGraphViewOptions {
  doc: Ref<StudioProject | null>;
  /** Applies an operation batch. The same path every other edit takes. */
  edit: (ops: Op[], meta: { label: string; coalesceKey?: string }) => void;
}

export function createStudioGraphView(options: StudioGraphViewOptions) {
  // Aliased because the track helpers below take their own `options`.
  const options0 = options;
  const selection = ref<string[]>([]);
  const selectedEdges = ref<string[]>([]);
  const locked = ref(false);
  /**
   * Why the last attempted connection was refused.
   *
   * Held rather than thrown away: a wire that springs back with no explanation
   * is the single most frustrating thing a node editor can do.
   */
  const lastRefusal = ref("");
  const clipboard = ref<Clipboard | null>(null);
  /**
   * What Vue Flow measured each card at.
   *
   * View state, not document state: a card's height is a fact about this
   * build's rendering, and the document is shared with clients that render
   * nothing. Track groups are sized from it, which is what keeps a group
   * fitting its members rather than a guess at them.
   */
  const sizes = ref<NodeSizes>({});

  const flow = computed(() =>
    options.doc.value
      ? project(options.doc.value, sizes.value)
      : { nodes: [], edges: [] },
  );

  const diagnostics = computed<Diagnostic[]>(() =>
    options.doc.value ? validateGraph(options.doc.value) : [],
  );

  /** The palette, grouped by category. */
  const palette = computed(() => {
    const byCategory = new Map<
      string,
      Array<{ type: string; title: string }>
    >();
    for (const { manifest } of allNodeDefinitions()) {
      const entry = { type: manifest.type, title: manifest.title };
      const list = byCategory.get(manifest.category);
      if (list) list.push(entry);
      else byCategory.set(manifest.category, [entry]);
    }
    return [...byCategory.entries()].map(([category, items]) => ({
      category,
      items,
    }));
  });

  function apply(ops: Op[], label: string, coalesceKey?: string): void {
    if (ops.length === 0) return;
    options.edit(ops, { label, coalesceKey });
  }

  /** Adds a node from the palette at a canvas position. */
  function addNode(type: string, at: { x: number; y: number }): string | null {
    const doc = options.doc.value;
    if (!doc || locked.value) return null;

    const id = newNodeId(doc, type);
    apply(
      [
        { op: GRAPH_NODE_ADD, args: { node: { id, type, realm: "rt" } } },
        {
          op: CANVAS_NODE_MOVE,
          args: { id, x: Math.round(at.x), y: Math.round(at.y) },
        },
      ],
      `Add ${type}`,
    );
    selection.value = [id];
    return id;
  }

  /**
   * Connects two ports, or explains why not.
   *
   * Returns the refusal so the caller can show it immediately; it is also kept
   * in `lastRefusal` for a status strip.
   */
  function connect(connection: {
    source?: string | null;
    target?: string | null;
    sourceHandle?: string | null;
    targetHandle?: string | null;
  }): { ok: boolean; reason?: string } {
    const doc = options.doc.value;
    if (!doc || locked.value) return { ok: false };

    const edge = connectionToEdge(connection, "");
    if (!edge) {
      lastRefusal.value = "drag from a port to a port";
      return { ok: false, reason: lastRefusal.value };
    }

    const check = canConnect(doc, edge.from, edge.to);
    if (!check.ok) {
      lastRefusal.value = check.reason ?? "that connection is not allowed";
      return { ok: false, reason: lastRefusal.value };
    }

    lastRefusal.value = "";
    apply(
      [
        {
          op: GRAPH_EDGE_ADD,
          args: { edge: { ...edge, id: newEdgeId(doc) } },
        },
      ],
      "Connect",
    );
    return { ok: true };
  }

  /**
   * Whether a wire may be dropped here, for Vue Flow's own validation.
   *
   * Vue Flow asks this about every edge it is handed, not only about a wire
   * being dragged — each time the edge array is replaced it re-validates the
   * lot. An edge already in the document must therefore answer yes, whatever
   * `canConnect` would say: that check refuses a duplicate of an existing
   * edge, which is exactly what an existing edge looks like, and refusing it
   * makes Vue Flow drop every wire the moment anything else changes. Whether
   * such an edge is *sound* is the diagnostics strip's job; hiding it is not
   * an answer.
   */
  function isValidConnection(connection: {
    source?: string | null;
    target?: string | null;
    sourceHandle?: string | null;
    targetHandle?: string | null;
  }): boolean {
    const doc = options.doc.value;
    if (!doc) return false;
    const edge = connectionToEdge(connection, "");
    if (!edge) return false;
    if (hasEdge(doc, edge)) return true;
    return canConnect(doc, edge.from, edge.to).ok;
  }

  /** Whether the document already holds this exact wire. */
  function hasEdge(
    doc: StudioProject,
    edge: { from: { node: string; port: string }; to: { node: string; port: string } },
  ): boolean {
    return (doc.graph?.edges ?? []).some(
      (existing) =>
        existing.from.node === edge.from.node &&
        existing.from.port === edge.from.port &&
        existing.to.node === edge.to.node &&
        existing.to.port === edge.to.port,
    );
  }

  /**
   * Records what the canvas measured.
   *
   * Only sizes that changed are written, so a resize observer reporting the
   * same numbers again does not recompute every group for nothing.
   */
  function setNodeSizes(
    entries: Array<{ id: string; w: number; h: number }>,
  ): void {
    let next: Record<string, { w: number; h: number }> | null = null;
    for (const entry of entries) {
      const current = sizes.value[entry.id];
      if (current && current.w === entry.w && current.h === entry.h) continue;
      next ??= { ...sizes.value };
      next[entry.id] = { w: entry.w, h: entry.h };
    }
    if (next) sizes.value = next;
  }

  function removeEdges(ids: readonly string[]): void {
    const doc = options.doc.value;
    if (!doc || locked.value) return;
    const known = new Set((doc.graph?.edges ?? []).map((edge) => edge.id));
    apply(
      ids
        .filter((id) => known.has(id))
        .map((id) => ({ op: GRAPH_EDGE_REMOVE, args: { id } })),
      "Disconnect",
    );
  }

  /**
   * Deletes nodes, with the edges touching them and their canvas positions.
   *
   * All three, because the document's integrity rules require it: an edge may
   * not name a missing node, and a canvas entry may not either. Removing only
   * the node produces a batch the validator rejects, so the user's delete
   * appears to do nothing at all — which is how this was found.
   */
  function removeNodes(ids: readonly string[]): void {
    const doc = options.doc.value;
    if (!doc || locked.value) return;

    const doomed = new Set(ids);
    const ops: Op[] = [];

    for (const edge of doc.graph?.edges ?? []) {
      if (doomed.has(edge.from.node) || doomed.has(edge.to.node)) {
        ops.push({ op: GRAPH_EDGE_REMOVE, args: { id: edge.id } });
      }
    }
    for (const id of Object.keys(doc.canvas?.nodes ?? {})) {
      if (doomed.has(id)) {
        ops.push({ op: CANVAS_NODE_CLEAR, args: { id } });
      }
    }
    for (const node of doc.graph?.nodes ?? []) {
      if (doomed.has(node.id)) {
        ops.push({ op: GRAPH_NODE_REMOVE, args: { id: node.id } });
      }
    }

    apply(ops, ids.length > 1 ? `Delete ${ids.length} nodes` : "Delete node");
    selection.value = selection.value.filter((id) => !doomed.has(id));
  }

  /** Deletes whatever is selected — nodes, edges, or both. */
  function deleteSelection(): void {
    if (selectedEdges.value.length > 0) removeEdges(selectedEdges.value);
    if (selection.value.length > 0) removeNodes(selection.value);
    selectedEdges.value = [];
  }

  /**
   * Writes parameter values.
   *
   * `coalesceKey` groups a drag into one undo step. It is per node and per
   * parameter, so dragging one fader and then another produces two steps rather
   * than one that undoes both.
   */
  function setParams(
    id: string,
    params: Record<string, unknown>,
    coalesceKey?: string,
  ): void {
    if (locked.value) return;
    apply(
      [{ op: GRAPH_NODE_SET_PARAMS, args: { id, params } }],
      "Edit parameter",
      coalesceKey,
    );
  }

  function setBypass(id: string, bypass: boolean): void {
    if (locked.value) return;
    apply(
      [{ op: GRAPH_NODE_SET_BYPASS, args: { id, bypass } }],
      bypass ? "Bypass" : "Enable",
    );
  }

  /** Records a drag. Coalesced, so one gesture is one undo step. */
  function moveNodes(
    moves: Array<{ id: string; position: { x: number; y: number } }>,
  ): void {
    const doc = options.doc.value;
    if (!doc || locked.value) return;
    apply(moveOps(doc, moves, sizes.value), "Move", "graph-move");
  }

  /**
   * Sets a modulation edge's depth.
   *
   * Coalesced per edge, so dragging the amount is one undo step. The edge is
   * replaced rather than mutated because the operation vocabulary has no
   * "change an edge" verb — an edge is identified by what it connects, and
   * changing that is a different edge.
   */
  function setModulationAmount(edgeId: string, amount: number): void {
    const doc = options.doc.value;
    if (!doc || locked.value) return;
    const edge = (doc.graph?.edges ?? []).find((e) => e.id === edgeId);
    if (!edge) return;

    apply(
      [
        { op: GRAPH_EDGE_REMOVE, args: { id: edgeId } },
        {
          op: GRAPH_EDGE_ADD,
          args: { edge: { ...edge, amount } },
        },
      ],
      "Modulation amount",
      `mod-${edgeId}`,
    );
  }

  /** Adds a track with its spine, wired, in one batch. */
  function addTrack(options: {
    name: string;
    instrument?: string;
  }): string | null {
    const doc = options0.doc.value;
    if (!doc || locked.value) return null;

    const result = addTrackOps(doc, options);
    apply(result.ops, `Add track ${options.name}`);
    // Selecting the instrument, or the input when there is none, so the
    // inspector shows something useful the moment the track appears.
    selection.value = [result.nodes.instrument ?? result.nodes.input];
    return result.trackId;
  }

  function removeTrack(trackId: string): void {
    const doc = options0.doc.value;
    if (!doc || locked.value) return;
    apply(removeTrackOps(doc, trackId), "Delete track");
  }

  function updateTrack(
    trackId: string,
    changes: Parameters<typeof updateTrackOps>[2],
  ): void {
    const doc = options0.doc.value;
    if (!doc || locked.value) return;
    apply(updateTrackOps(doc, trackId, changes), "Update track");
  }

  /** Arms one track for live input, disarming the rest. */
  function armTrack(trackId: string | null): void {
    const doc = options0.doc.value;
    if (!doc || locked.value) return;
    apply(armTrackOps(doc, trackId), "Arm track");
  }

  /** Mutes a track by writing its channel's own mute parameter. */
  function muteTrack(trackId: string, muted: boolean): void {
    const doc = options0.doc.value;
    if (!doc || locked.value) return;
    const channel = (doc.tracks ?? []).find((track) => track.id === trackId)
      ?.nodes?.channel;
    if (!channel) return;
    setParams(channel, { mute: muted ? 1 : 0 });
  }

  function copy(): void {
    const doc = options.doc.value;
    if (!doc || selection.value.length === 0) return;
    clipboard.value = copySelection(doc, selection.value);
  }

  function paste(at?: { x: number; y: number }): void {
    const doc = options.doc.value;
    const board = clipboard.value;
    if (!doc || !board || board.nodes.length === 0 || locked.value) return;

    // Pasting at the pointer means offsetting by the difference between there
    // and where the copied nodes were, so the shape of the selection survives.
    let offset = { x: 32, y: 32 };
    if (at) {
      const first = board.positions[board.nodes[0].id];
      if (first) offset = { x: at.x - first.x, y: at.y - first.y };
    }

    const { ops, idMap } = pasteOps(doc, board, { offset });
    apply(ops, `Paste ${board.nodes.length} nodes`);
    selection.value = [...idMap.values()];
  }

  function duplicate(): void {
    const doc = options.doc.value;
    if (!doc || selection.value.length === 0 || locked.value) return;
    const { ops, idMap } = duplicateOps(doc, selection.value);
    apply(ops, "Duplicate");
    selection.value = [...idMap.values()];
  }

  /**
   * Moves the selection to the next node along.
   *
   * Follows edges where there are any and falls back to document order, so the
   * keyboard walks the signal chain rather than a scatter of positions. A
   * canvas reachable only by pointer is one a keyboard user cannot use at all,
   * and "next node" is the smallest thing that makes it navigable.
   */
  function selectRelative(direction: "next" | "previous"): void {
    const doc = options.doc.value;
    const nodes = doc?.graph?.nodes ?? [];
    if (nodes.length === 0) return;

    const current = selection.value[0];
    if (!current) {
      selection.value = [nodes[0].id];
      return;
    }

    const downstream = (doc?.graph?.edges ?? [])
      .filter((edge) =>
        direction === "next"
          ? edge.from.node === current
          : edge.to.node === current,
      )
      .map((edge) => (direction === "next" ? edge.to.node : edge.from.node));

    if (downstream.length > 0) {
      selection.value = [downstream[0]];
      return;
    }

    // Nothing connected that way: fall back to document order so the keyboard
    // can still reach an unconnected node.
    const at = nodes.findIndex((node) => node.id === current);
    const step = direction === "next" ? 1 : -1;
    const wrapped = (at + step + nodes.length) % nodes.length;
    selection.value = [nodes[wrapped].id];
  }

  /** Selects everything, for a select-all shortcut. */
  function selectAll(): void {
    selection.value = (options.doc.value?.graph?.nodes ?? []).map(
      (node) => node.id,
    );
  }

  /** Focuses one node and its edge, for a diagnostics click. */
  function reveal(target: { nodeId?: string; edgeId?: string }): void {
    selection.value = target.nodeId ? [target.nodeId] : [];
    selectedEdges.value = target.edgeId ? [target.edgeId] : [];
  }

  function autoLayout(direction: "LR" | "TB" = "LR"): void {
    const doc = options.doc.value;
    if (!doc || locked.value) return;
    apply(autoLayoutOps(doc, direction, sizes.value), "Auto layout");
  }

  return {
    flow,
    diagnostics,
    palette,
    selection,
    selectedEdges,
    locked,
    lastRefusal,
    hasClipboard: computed(() => (clipboard.value?.nodes.length ?? 0) > 0),

    addNode,
    connect,
    isValidConnection,
    removeEdges,
    removeNodes,
    deleteSelection,
    setBypass,
    setParams,
    setModulationAmount,
    moveNodes,
    setNodeSizes,
    copy,
    paste,
    duplicate,
    addTrack,
    removeTrack,
    updateTrack,
    armTrack,
    muteTrack,
    autoLayout,
    selectRelative,
    selectAll,
    reveal,
  };
}

export type StudioGraphView = ReturnType<typeof createStudioGraphView>;
