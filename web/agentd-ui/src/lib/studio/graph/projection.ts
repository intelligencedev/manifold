import {
  nodeDefinition,
  type NodeManifest,
  type PortSpec,
} from "@/lib/studio/engine/nodes";
import { computeAutoLayout, type LayoutDirection } from "@/lib/warppLayout";
import { CANVAS_NODE_MOVE, type Op } from "@/lib/studio/model";
import type {
  StudioCanvasNode,
  StudioGraphEdge,
  StudioGraphNode,
  StudioProject,
  StudioTrack,
} from "@/types/studio";

import { paramPort, portsOf } from "./portTypes";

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
 *
 * **A node's size is measured, not stored.** The document records positions
 * only; how tall a card is depends on how many ports it draws and the font it
 * draws them in, which the document has no business knowing. The canvas reports
 * what Vue Flow measured through {@link NodeSizes}, and until it has, a group
 * is sized from a fallback close to a typical card so it is merely loose rather
 * than wrong.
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

/**
 * Fallback card size before the canvas has measured anything.
 *
 * Roughly a card with one port each side. Deliberately not WARPP's card size:
 * a Studio node is a good deal smaller, and sizing groups from the wrong
 * defaults is what made every track's box hang loose around its members.
 */
export const NODE_WIDTH = 176;
export const NODE_HEIGHT = 72;

/** Measured node sizes, keyed by node id, as reported by the canvas. */
export type NodeSizes = Readonly<Record<string, { w: number; h: number }>>;

/**
 * A parameter a wire may be dropped on.
 *
 * Every parameter is a modulation target, so every one gets a handle — not
 * only the ones something happens to be wired to. A node whose modulatable
 * inputs are invisible until connected cannot be patched by looking at it.
 */
export interface ParamHandle {
  /** The parameter's name, which is what the row is labelled. */
  name: string;
  /** The handle id, and the port name a document edge uses: `param:<name>`. */
  handle: string;
}

export interface FlowNodeData {
  manifest: NodeManifest | null;
  title: string;
  category: string;
  inputs: PortSpec[];
  outputs: PortSpec[];
  /** Modulation targets, drawn as inputs below the declared ports. */
  params: ParamHandle[];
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
 * How big a node is on the canvas.
 *
 * Measured size first, then anything the document recorded, then the fallback.
 * The measurement wins because it is what is actually on screen; the recorded
 * size exists for documents written by tools that lay nodes out themselves.
 */
function sizeOf(
  doc: StudioProject,
  id: string,
  sizes: NodeSizes,
): { w: number; h: number } {
  const measured = sizes[id];
  if (measured && measured.w > 0 && measured.h > 0) return measured;
  const stored = doc.canvas?.nodes?.[id];
  return { w: stored?.w ?? NODE_WIDTH, h: stored?.h ?? NODE_HEIGHT };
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
  sizes: NodeSizes = {},
): GroupBox {
  if (members.length === 0) {
    return {
      x: 0,
      y: 0,
      width: NODE_WIDTH + GROUP_PADDING * 2,
      height: NODE_HEIGHT + GROUP_PADDING * 2 + GROUP_HEADER,
    };
  }

  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;

  for (const member of members) {
    const at = positionOf(doc, member.id);
    const size = sizeOf(doc, member.id, sizes);
    minX = Math.min(minX, at.x);
    minY = Math.min(minY, at.y);
    maxX = Math.max(maxX, at.x + size.w);
    maxY = Math.max(maxY, at.y + size.h);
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
export function project(doc: StudioProject, sizes: NodeSizes = {}): Projection {
  const byTrack = membersByTrack(doc);
  const nodes: FlowNode[] = [];

  const boxes = new Map<string, GroupBox>();
  for (const track of doc.tracks ?? []) {
    const members = byTrack.get(track.id) ?? [];
    const box = groupBox(doc, members, sizes);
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
        params: (definition?.manifest.params ?? []).map((param) => ({
          name: param.name,
          handle: paramPort(param.name),
        })),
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
  sizes: NodeSizes = {},
): Op | null {
  const node = (doc.graph?.nodes ?? []).find((n) => n.id === nodeId);
  if (!node) return null;

  let absolute = position;
  if (node.track_id) {
    const members = membersByTrack(doc).get(node.track_id) ?? [];
    const box = groupBox(doc, members, sizes);
    absolute = { x: position.x + box.x, y: position.y + box.y };
  }

  return moveTo(doc, nodeId, absolute);
}

/** A move to an absolute position, or null when the node is already there. */
function moveTo(
  doc: StudioProject,
  nodeId: string,
  absolute: { x: number; y: number },
): Op | null {
  const current = positionOf(doc, nodeId);
  // Rounded before comparing: Vue Flow reports fractional pixels during a drag,
  // and storing them would make every document differ from itself after a
  // round trip through the canvas.
  const x = Math.round(absolute.x);
  const y = Math.round(absolute.y);
  if (x === Math.round(current.x) && y === Math.round(current.y)) return null;

  return { op: CANVAS_NODE_MOVE, args: { id: nodeId, x, y } };
}

/**
 * Move operations for a whole drag, skipping the nodes that did not move.
 *
 * A dragged track group moves its members. The group has no position of its
 * own to record — it is derived from the members — so the drag becomes one
 * move per member by the distance the group travelled. Vue Flow does not
 * report a child's position when its parent is the thing being dragged, so a
 * member explicitly in the drag and its group both moving cannot happen in one
 * gesture; an explicit move wins regardless, so nothing is moved twice.
 */
export function moveOps(
  doc: StudioProject,
  moves: Array<{ id: string; position: { x: number; y: number } }>,
  sizes: NodeSizes = {},
): Op[] {
  const ops = new Map<string, Op>();
  const groups: typeof moves = [];

  for (const move of moves) {
    if (trackIdOf(move.id) !== null) {
      groups.push(move);
      continue;
    }
    const op = moveOp(doc, move.id, move.position, sizes);
    if (op) ops.set(move.id, op);
  }

  if (groups.length > 0) {
    const byTrack = membersByTrack(doc);
    for (const move of groups) {
      const members = byTrack.get(trackIdOf(move.id)!) ?? [];
      const box = groupBox(doc, members, sizes);
      const dx = move.position.x - box.x;
      const dy = move.position.y - box.y;
      for (const member of members) {
        if (ops.has(member.id)) continue;
        const at = positionOf(doc, member.id);
        const op = moveTo(doc, member.id, { x: at.x + dx, y: at.y + dy });
        if (op) ops.set(member.id, op);
      }
    }
  }

  return [...ops.values()];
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
  sizes: NodeSizes = {},
): Op[] {
  const nodes = (doc.graph?.nodes ?? []).map((node) => {
    const size = sizeOf(doc, node.id, sizes);
    return {
      id: node.id,
      parentNode: node.track_id ? groupId(node.track_id) : undefined,
      width: size.w,
      height: size.h,
    };
  });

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
