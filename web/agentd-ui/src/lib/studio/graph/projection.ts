import {
  nodeDefinition,
  type NodeManifest,
  type PortSpec,
} from "@/lib/studio/engine/nodes";
import {
  computeAutoLayout,
  DEFAULT_NODE_HEIGHT,
  DEFAULT_NODE_WIDTH,
  type LayoutDirection,
} from "@/lib/warppLayout";
import { CANVAS_NODE_MOVE, type Op } from "@/lib/studio/model";
import type {
  StudioCanvasNode,
  StudioGraphEdge,
  StudioGraphNode,
  StudioProject,
  StudioTrack,
} from "@/types/studio";

import { portsOf } from "./portTypes";

/**
 * The document as a canvas, and back again.
 *
 * Two representations of one graph. The document is the truth — it is what is
 * saved, synced, undone and rendered — and Vue Flow's node and edge arrays are a
 * view of it. Everything here is a pure function between the two, so the canvas
 * component never has to hold a second copy of the graph that could drift from
 * the one being played.
 *
 * **Coordinates are the part that bites.** Vue Flow positions a child relative
 * to its parent group; `doc.canvas` is a flat sidecar of absolute positions
 * whose keys must each name a node in `graph.nodes`. So projecting a grouped
 * node means subtracting its group's origin, and reading a drag back means
 * adding it again. Getting that wrong does not throw — it silently stacks every
 * track's nodes on top of each other at the origin, which looks like a layout
 * bug rather than a coordinate-space bug.
 *
 * **A track group has no stored position.** It cannot: the sidecar's keys must
 * name graph nodes, and a track is not one. Its position and size are derived
 * from the bounding box of its members, which means membership is the only
 * thing that has to be stored, and there is no second position to keep in step
 * when a node joins or leaves a track.
 */

/** Vue Flow node types this projection emits. */
export const NODE_TYPE = "studioNode";
export const GROUP_TYPE = "studioGroup";

/** Prefix for a track's group node, so its id cannot collide with a node id. */
export const GROUP_PREFIX = "track:";

export function groupId(trackId: string): string {
  return `${GROUP_PREFIX}${trackId}`;
}

export function trackIdOf(groupNodeId: string): string | null {
  return groupNodeId.startsWith(GROUP_PREFIX)
    ? groupNodeId.slice(GROUP_PREFIX.length)
    : null;
}

/** Space left around a track group's members. */
export const GROUP_PADDING = 24;
/** Extra space at the top of a group for its title. */
export const GROUP_HEADER = 28;

export interface FlowNodeData {
  manifest: NodeManifest | null;
  title: string;
  category: string;
  inputs: PortSpec[];
  outputs: PortSpec[];
  bypass: boolean;
  realm: string;
  /** True when this build cannot construct the type; it draws as a stub. */
  unknown: boolean;
  trackId?: string;
}

export interface FlowGroupData {
  track: StudioTrack;
  memberCount: number;
}

export interface FlowNode {
  id: string;
  type: typeof NODE_TYPE | typeof GROUP_TYPE;
  position: { x: number; y: number };
  data: FlowNodeData | FlowGroupData;
  parentNode?: string;
  /** Groups are sized explicitly; plain nodes size themselves. */
  style?: { width: string; height: string };
  /** Vue Flow draws lower z first; groups must sit behind their members. */
  zIndex?: number;
  selectable?: boolean;
}

export interface FlowEdge {
  id: string;
  source: string;
  target: string;
  /** Port names, which is how a connection maps back to a document edge. */
  sourceHandle: string;
  targetHandle: string;
  data: { amount?: number; modulation: boolean };
}

export interface Projection {
  nodes: FlowNode[];
  edges: FlowEdge[];
}

/** Where a node sits, falling back to the origin when nothing is recorded. */
function positionOf(doc: StudioProject, id: string): { x: number; y: number } {
  const stored: StudioCanvasNode | undefined = doc.canvas?.nodes?.[id];
  return { x: stored?.x ?? 0, y: stored?.y ?? 0 };
}

/**
 * Groups nodes by the track that owns them.
 *
 * `track_id` on the node is the authority rather than the track's `nodes`
 * spine: the spine names three specific roles, and a track can own effects
 * beyond those three.
 */
function membersByTrack(doc: StudioProject): Map<string, StudioGraphNode[]> {
  const byTrack = new Map<string, StudioGraphNode[]>();
  const trackIds = new Set((doc.tracks ?? []).map((track) => track.id));

  for (const node of doc.graph?.nodes ?? []) {
    if (!node.track_id || !trackIds.has(node.track_id)) continue;
    const list = byTrack.get(node.track_id);
    if (list) list.push(node);
    else byTrack.set(node.track_id, [node]);
  }
  return byTrack;
}

export interface GroupBox {
  x: number;
  y: number;
  width: number;
  height: number;
}

/**
 * The box a track's group occupies, from where its members sit.
 *
 * Derived rather than stored, so adding a node to a track cannot leave the
 * group's own position stale. An empty track still gets a box, because a group
 * that vanishes when its last node is deleted takes the drop target with it.
 */
export function groupBox(
  doc: StudioProject,
  members: StudioGraphNode[],
): GroupBox {
  if (members.length === 0) {
    return {
      x: 0,
      y: 0,
      width: DEFAULT_NODE_WIDTH + GROUP_PADDING * 2,
      height: DEFAULT_NODE_HEIGHT + GROUP_PADDING * 2 + GROUP_HEADER,
    };
  }

  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;

  for (const member of members) {
    const at = positionOf(doc, member.id);
    const size = doc.canvas?.nodes?.[member.id];
    minX = Math.min(minX, at.x);
    minY = Math.min(minY, at.y);
    maxX = Math.max(maxX, at.x + (size?.w ?? DEFAULT_NODE_WIDTH));
    maxY = Math.max(maxY, at.y + (size?.h ?? DEFAULT_NODE_HEIGHT));
  }

  return {
    x: minX - GROUP_PADDING,
    y: minY - GROUP_PADDING - GROUP_HEADER,
    width: maxX - minX + GROUP_PADDING * 2,
    height: maxY - minY + GROUP_PADDING * 2 + GROUP_HEADER,
  };
}

/**
 * Projects the document onto Vue Flow's node and edge arrays.
 *
 * Job-realm nodes are included. They do not make sound, but they are part of
 * the patch the user drew, and hiding them would make an AI pipeline invisible
 * on the canvas that is supposed to show the whole song.
 */
export function project(doc: StudioProject): Projection {
  const byTrack = membersByTrack(doc);
  const nodes: FlowNode[] = [];

  const boxes = new Map<string, GroupBox>();
  for (const track of doc.tracks ?? []) {
    const members = byTrack.get(track.id) ?? [];
    const box = groupBox(doc, members);
    boxes.set(track.id, box);

    nodes.push({
      id: groupId(track.id),
      type: GROUP_TYPE,
      position: { x: box.x, y: box.y },
      data: { track, memberCount: members.length },
      style: { width: `${box.width}px`, height: `${box.height}px` },
      // Behind its members, or the group's own surface swallows every click
      // meant for a node inside it.
      zIndex: 0,
    });
  }

  for (const node of doc.graph?.nodes ?? []) {
    const definition = nodeDefinition(node.type);
    const absolute = positionOf(doc, node.id);
    const box = node.track_id ? boxes.get(node.track_id) : undefined;

    nodes.push({
      id: node.id,
      type: NODE_TYPE,
      // Relative to the group when there is one. See the coordinates note above.
      position: box
        ? { x: absolute.x - box.x, y: absolute.y - box.y }
        : absolute,
      parentNode: box ? groupId(node.track_id!) : undefined,
      data: {
        manifest: definition?.manifest ?? null,
        title: node.title || definition?.manifest.title || node.type,
        category: definition?.manifest.category ?? "util",
        inputs: portsOf(node, "input"),
        outputs: portsOf(node, "output"),
        bypass: node.bypass === true,
        realm: node.realm,
        unknown: node.realm === "rt" && !definition,
        trackId: node.track_id,
      },
      zIndex: 1,
    });
  }

  const edges: FlowEdge[] = (doc.graph?.edges ?? []).map((edge) => ({
    id: edge.id,
    source: edge.from.node,
    target: edge.to.node,
    sourceHandle: edge.from.port,
    targetHandle: edge.to.port,
    data: {
      amount: edge.amount,
      modulation: edge.to.port.startsWith("param:"),
    },
  }));

  return { nodes, edges };
}

/**
 * Turns a node's on-canvas position back into an operation.
 *
 * Takes the position Vue Flow reports, which is relative to a parent group when
 * the node has one, and converts back to the absolute coordinate the document
 * stores. Returns null when nothing moved, so a click that merely selects a
 * node does not push an undo entry.
 */
export function moveOp(
  doc: StudioProject,
  nodeId: string,
  position: { x: number; y: number },
): Op | null {
  const node = (doc.graph?.nodes ?? []).find((n) => n.id === nodeId);
  if (!node) return null;

  let absolute = position;
  if (node.track_id) {
    const members = membersByTrack(doc).get(node.track_id) ?? [];
    const box = groupBox(doc, members);
    absolute = { x: position.x + box.x, y: position.y + box.y };
  }

  const current = positionOf(doc, nodeId);
  // Rounded before comparing: Vue Flow reports fractional pixels during a drag,
  // and storing them would make every document differ from itself after a
  // round trip through the canvas.
  const x = Math.round(absolute.x);
  const y = Math.round(absolute.y);
  if (x === Math.round(current.x) && y === Math.round(current.y)) return null;

  return { op: CANVAS_NODE_MOVE, args: { id: nodeId, x, y } };
}

/** Move operations for a whole drag, skipping the nodes that did not move. */
export function moveOps(
  doc: StudioProject,
  moves: Array<{ id: string; position: { x: number; y: number } }>,
): Op[] {
  const ops: Op[] = [];
  for (const move of moves) {
    const op = moveOp(doc, move.id, move.position);
    if (op) ops.push(op);
  }
  return ops;
}

/**
 * Auto-layout, as a batch of move operations.
 *
 * Laid out per scope by the existing dagre helper, with each track's group as a
 * scope, so a track's nodes stay inside their own group rather than being
 * interleaved with another's.
 */
export function autoLayoutOps(
  doc: StudioProject,
  direction: LayoutDirection = "LR",
): Op[] {
  const nodes = (doc.graph?.nodes ?? []).map((node) => ({
    id: node.id,
    parentNode: node.track_id ? groupId(node.track_id) : undefined,
    width: doc.canvas?.nodes?.[node.id]?.w ?? DEFAULT_NODE_WIDTH,
    height: doc.canvas?.nodes?.[node.id]?.h ?? DEFAULT_NODE_HEIGHT,
  }));

  const edges = (doc.graph?.edges ?? []).map((edge) => ({
    source: edge.from.node,
    target: edge.to.node,
  }));

  const positions = computeAutoLayout(nodes, edges, direction);

  const ops: Op[] = [];
  for (const [id, position] of positions) {
    const current = positionOf(doc, id);
    const x = Math.round(position.x);
    const y = Math.round(position.y);
    if (x === Math.round(current.x) && y === Math.round(current.y)) continue;
    ops.push({ op: CANVAS_NODE_MOVE, args: { id, x, y } });
  }
  return ops;
}

/**
 * The document edge a Vue Flow connection describes.
 *
 * Returns null for a connection missing a handle. Vue Flow allows a node-level
 * connection when a node has a single handle, and accepting that here would
 * invent a port name — which would resolve to nothing and fail later, further
 * from the cause.
 */
export function connectionToEdge(
  connection: {
    source?: string | null;
    target?: string | null;
    sourceHandle?: string | null;
    targetHandle?: string | null;
  },
  id: string,
): StudioGraphEdge | null {
  if (
    !connection.source ||
    !connection.target ||
    !connection.sourceHandle ||
    !connection.targetHandle
  ) {
    return null;
  }
  return {
    id,
    from: { node: connection.source, port: connection.sourceHandle },
    to: { node: connection.target, port: connection.targetHandle },
  };
}
