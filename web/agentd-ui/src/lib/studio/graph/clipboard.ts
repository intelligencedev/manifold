import {
  CANVAS_NODE_MOVE,
  GRAPH_EDGE_ADD,
  GRAPH_NODE_ADD,
  type Op,
} from "@/lib/studio/model";
import type {
  StudioGraphEdge,
  StudioGraphNode,
  StudioProject,
} from "@/types/studio";

import { newEdgeId, newNodeId } from "./ids";

/**
 * Copy, paste and duplicate.
 *
 * Pure functions over the document, so the same logic serves the keyboard, the
 * context menu and the palette's duplicate action, and so the interesting part —
 * remapping identifiers — is testable without a canvas.
 *
 * Copies are made by explicit field copies rather than `structuredClone`. The
 * document reaching this code is wrapped in Vue's reactivity, and
 * `structuredClone` throws on a Proxy — a `DataCloneError` from the middle of a
 * copy-paste, which points nowhere near the cause. This also follows
 * `model/clone.ts`: the opaque `state` blob is shared by reference, which is
 * safe because no operation edits inside it.
 *
 * **Only internal edges travel.** An edge is copied when both of its endpoints
 * are in the selection. Copying a half-edge would either dangle or silently
 * reattach to whatever the original was connected to, and the second is worse:
 * pasting a copy of a synth would wire it into the original's channel, so the
 * user hears a mysterious doubling rather than a new voice they can place.
 */

export interface Clipboard {
  nodes: StudioGraphNode[];
  edges: StudioGraphEdge[];
  /** Absolute positions of the copied nodes, keyed by their original id. */
  positions: Record<string, { x: number; y: number }>;
}

export function copySelection(
  doc: StudioProject,
  nodeIds: readonly string[],
): Clipboard {
  const selected = new Set(nodeIds);
  const nodes = (doc.graph?.nodes ?? []).filter((node) =>
    selected.has(node.id),
  );

  const edges = (doc.graph?.edges ?? []).filter(
    (edge) => selected.has(edge.from.node) && selected.has(edge.to.node),
  );

  const positions: Record<string, { x: number; y: number }> = {};
  for (const node of nodes) {
    const at = doc.canvas?.nodes?.[node.id];
    if (at) positions[node.id] = { x: at.x, y: at.y };
  }

  // Copied, so a later edit to the document cannot reach back and change what
  // is on the clipboard.
  return {
    nodes: nodes.map(cloneNode),
    edges: edges.map(cloneEdge),
    positions,
  };
}

function cloneNode(node: StudioGraphNode): StudioGraphNode {
  const copy: StudioGraphNode = { ...node };
  if (node.params) copy.params = { ...node.params };
  return copy;
}

function cloneEdge(edge: StudioGraphEdge): StudioGraphEdge {
  return {
    ...edge,
    from: { ...edge.from },
    to: { ...edge.to },
  };
}

/**
 * What happens to the copies' track membership.
 *
 * Three distinct states, spelled out rather than encoded in `undefined`. An
 * earlier version used `undefined` for both "caller said nothing" and "detach",
 * which meant duplicate had no way to say "keep" — it passed `undefined` to mean
 * the former and got the latter.
 */
export type TrackPlacement = "detach" | "keep" | { id: string };

export interface PasteOptions {
  /** Added to every pasted position, so a paste does not land under the original. */
  offset?: { x: number; y: number };
  /**
   * Defaults to `detach`, which is right for a paste into open canvas: keeping
   * the original's `track_id` would silently make the copy part of a track it
   * is nowhere near, and the track's spine would then claim nodes the user
   * never put there.
   */
  track?: TrackPlacement;
}

export interface PasteResult {
  ops: Op[];
  /** Old id to new id, so the caller can select what it just pasted. */
  idMap: Map<string, string>;
}

export function pasteOps(
  doc: StudioProject,
  clipboard: Clipboard,
  options: PasteOptions = {},
): PasteResult {
  const offset = options.offset ?? { x: 32, y: 32 };
  const idMap = new Map<string, string>();
  const ops: Op[] = [];

  // Ids are reserved as they are generated: the document does not change until
  // the whole batch applies, so without this every node in one paste could be
  // handed the same id.
  const takenNodes = new Set<string>();
  const takenEdges = new Set<string>();

  for (const node of clipboard.nodes) {
    const id = newNodeId(doc, node.type, takenNodes);
    takenNodes.add(id);
    idMap.set(node.id, id);

    const copy: StudioGraphNode = { ...cloneNode(node), id };
    const placement = options.track ?? "detach";
    if (placement === "detach") delete copy.track_id;
    else if (placement !== "keep") copy.track_id = placement.id;

    ops.push({ op: GRAPH_NODE_ADD, args: { node: copy } });
  }

  for (const edge of clipboard.edges) {
    const from = idMap.get(edge.from.node);
    const to = idMap.get(edge.to.node);
    // Both ends are guaranteed present by copySelection, but a clipboard can
    // also arrive from another document or an older build.
    if (!from || !to) continue;

    const id = newEdgeId(doc, takenEdges);
    takenEdges.add(id);
    ops.push({
      op: GRAPH_EDGE_ADD,
      args: {
        edge: {
          ...cloneEdge(edge),
          id,
          from: { node: from, port: edge.from.port },
          to: { node: to, port: edge.to.port },
        },
      },
    });
  }

  for (const node of clipboard.nodes) {
    const id = idMap.get(node.id);
    const at = clipboard.positions[node.id];
    if (!id || !at) continue;
    ops.push({
      op: CANVAS_NODE_MOVE,
      args: {
        id,
        x: Math.round(at.x + offset.x),
        y: Math.round(at.y + offset.y),
      },
    });
  }

  return { ops, idMap };
}

/** Copy and paste in one step, which is what duplicate is. */
export function duplicateOps(
  doc: StudioProject,
  nodeIds: readonly string[],
  options: PasteOptions = {},
): PasteResult {
  return pasteOps(doc, copySelection(doc, nodeIds), {
    // A duplicate keeps its track: the user is extending a chain in place,
    // not moving a copy somewhere else.
    track: "keep",
    ...options,
  });
}
