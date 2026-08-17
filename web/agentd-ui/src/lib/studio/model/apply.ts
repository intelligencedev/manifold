/**
 * The reducer: the single path by which a Studio project document changes.
 *
 * This is the TypeScript mirror of Go's `internal/studio/ops/apply.go`. Both are
 * executed against the shared fixtures in `internal/studio/ops/testdata/`, which
 * — not either reducer — are the contract between them.
 */

import type {
  StudioCanvasNode,
  StudioClip,
  StudioGraphEdge,
  StudioGraphNode,
  StudioMarker,
  StudioMIDIClip,
  StudioNote,
  StudioProject,
  StudioTempoEvent,
  StudioTimeSignature,
  StudioTrack,
} from "@/types/studio";

import { cloneProject, deepCopy } from "./clone";
import {
  CANVAS_NODE_CLEAR,
  CANVAS_NODE_MOVE,
  CLIP_ADD,
  CLIP_MOVE,
  CLIP_REMOVE,
  CLIP_UPDATE,
  GRAPH_EDGE_ADD,
  GRAPH_EDGE_REMOVE,
  GRAPH_NODE_ADD,
  GRAPH_NODE_REMOVE,
  GRAPH_NODE_RENAME,
  GRAPH_NODE_SET_BYPASS,
  GRAPH_NODE_SET_PARAMS,
  LOOP_SET,
  MARKER_ADD,
  MARKER_REMOVE,
  NOTES_ADD,
  NOTES_REMOVE,
  NOTES_UPDATE,
  OPS_BATCH,
  PROJECT_RENAME,
  PROJECT_SET_SETTINGS,
  TEMPO_REMOVE_EVENT,
  TEMPO_SET_EVENT,
  TIMESIG_REMOVE_EVENT,
  TIMESIG_SET_EVENT,
  TRACK_ADD,
  TRACK_MOVE,
  TRACK_REMOVE,
  TRACK_UPDATE,
  newOp,
} from "./ops";
import type {
  BarArgs,
  BatchArgs,
  CanvasNodeMoveArgs,
  ClipAddArgs,
  ClipMoveArgs,
  ClipUpdateArgs,
  GraphEdgeAddArgs,
  GraphNodeAddArgs,
  GraphNodeBypassArgs,
  GraphNodeParamsArgs,
  GraphNodeRenameArgs,
  IDArgs,
  LoopArgs,
  MarkerAddArgs,
  MoveArgs,
  NoteChange,
  NotesAddArgs,
  NotesRemoveArgs,
  NotesUpdateArgs,
  Op,
  RenameArgs,
  SettingsArgs,
  TempoEventArgs,
  TickArgs,
  TimeSignatureArgs,
  TrackAddArgs,
  TrackUpdateArgs,
} from "./ops";
import { validateProject } from "./validate";

/** The result of a successful {@link applyOps} call. */
export interface ApplyResult {
  /** The new document. The one passed in is left untouched. */
  doc: StudioProject;
  /** The operations that undo this call, ordered for replay. */
  inverse: Op[];
}

/**
 * Runs a sequence of operations atomically and returns the new document plus the
 * inverse sequence that undoes it.
 *
 * Three properties callers depend on:
 *
 * - **Atomic.** If any operation fails, the error propagates and the input
 *   document is left exactly as it was, with no partial edit visible. A
 *   half-applied batch would corrupt a song in a way undo could not repair.
 * - **Pure.** The input is deep-copied first, so a caller's document is never
 *   mutated — including the arrays and objects inside it. Undo history holds
 *   references to previous documents, and aliasing would silently rewrite the
 *   past.
 * - **Validated.** The result must satisfy {@link validateProject}, so no
 *   operation can produce a document that later code has to defend against.
 *
 * The returned inverse is ordered for replay: applying it undoes this call.
 *
 * @throws Error describing the first operation that failed, or the way the
 * result was invalid.
 */
export function applyOps(doc: StudioProject, ...operations: Op[]): ApplyResult {
  const next = cloneProject(doc);
  const inverses: Op[] = [];

  for (let i = 0; i < operations.length; i += 1) {
    const op = operations[i];
    try {
      inverses.push(applyOne(next, op));
    } catch (err) {
      throw new Error(`op ${i} (${op.op}): ${messageOf(err)}`);
    }
  }

  const problem = validateProject(next);
  if (problem !== null) {
    throw new Error(`result is invalid: ${problem}`);
  }

  // Undo replays in reverse: the last edit must be undone first.
  inverses.reverse();
  return { doc: next, inverse: inverses };
}

function messageOf(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

function fail(message: string): never {
  throw new Error(message);
}

function decode<T>(op: Op): T {
  if (op.args === undefined || op.args === null) {
    fail(`${op.op} requires args`);
  }
  return op.args as T;
}

/** Quotes a value the way Go's %q does, so the messages read identically. */
function q(value: string): string {
  return JSON.stringify(value ?? "");
}

/**
 * Assigns a field that Go tags `omitempty`, deleting it when the value is the
 * Go zero value.
 *
 * The wire form is the contract between the two reducers, and Go drops such a
 * field rather than writing `false`, `0` or `""`. Leaving the key behind here
 * would make an otherwise-correct undo produce a document that no longer equals
 * the one before the edit.
 */
function setOmitEmpty(
  target: object,
  key: string,
  value: unknown,
  zero: unknown,
): void {
  const bag = target as Record<string, unknown>;
  if (value === zero) {
    delete bag[key];
    return;
  }
  bag[key] = value;
}

function asList<T>(items: T[] | undefined | null): T[] {
  return Array.isArray(items) ? items : [];
}

function num(value: number | undefined | null): number {
  return typeof value === "number" ? value : 0;
}

function str(value: string | undefined | null): string {
  return typeof value === "string" ? value : "";
}

function insertAt<T>(items: T[], index: number, value: T): T[] {
  return [...items.slice(0, index), value, ...items.slice(index)];
}

function removeAt<T>(items: T[], index: number): T[] {
  return [...items.slice(0, index), ...items.slice(index + 1)];
}

/**
 * Keeps tempo and time-signature maps ordered by their key, which both the
 * engine and the validator rely on.
 */
function insertSorted<T>(items: T[], value: T, key: (item: T) => number): T[] {
  let at = items.length;
  for (let i = 0; i < items.length; i += 1) {
    if (key(items[i]) > key(value)) {
      at = i;
      break;
    }
  }
  return insertAt(items, at, value);
}

// A reducer is a dispatch table: keeping it as one switch is what makes it
// reviewable against the operation vocabulary.
function applyOne(doc: StudioProject, op: Op): Op {
  switch (op.op) {
    case PROJECT_RENAME: {
      const args = decode<RenameArgs>(op);
      if (str(args.name) === "") {
        fail("name must not be empty");
      }
      const prev = doc.name;
      doc.name = args.name;
      return newOp(PROJECT_RENAME, { name: prev });
    }

    case PROJECT_SET_SETTINGS: {
      const args = decode<SettingsArgs>(op);
      const prev = doc.settings;
      doc.settings = deepCopy(args.settings);
      return newOp(PROJECT_SET_SETTINGS, { settings: prev });
    }

    case TEMPO_SET_EVENT: {
      const args = decode<TempoEventArgs>(op);
      return setTempoEvent(doc, args.event);
    }

    case TEMPO_REMOVE_EVENT: {
      const args = decode<TickArgs>(op);
      return removeTempoEvent(doc, num(args.tick));
    }

    case TIMESIG_SET_EVENT: {
      const args = decode<TimeSignatureArgs>(op);
      return setTimeSignature(doc, args.signature);
    }

    case TIMESIG_REMOVE_EVENT: {
      const args = decode<BarArgs>(op);
      return removeTimeSignature(doc, num(args.bar));
    }

    case LOOP_SET: {
      const args = decode<LoopArgs>(op);
      const prev = doc.settings.loop;
      doc.settings.loop = deepCopy(args.loop);
      return newOp(LOOP_SET, { loop: prev });
    }

    case TRACK_ADD:
      return addTrack(doc, decode<TrackAddArgs>(op));

    case TRACK_REMOVE:
      return removeTrack(doc, str(decode<IDArgs>(op).id));

    case TRACK_UPDATE:
      return updateTrack(doc, decode<TrackUpdateArgs>(op));

    case TRACK_MOVE:
      return moveTrack(doc, decode<MoveArgs>(op));

    case GRAPH_NODE_ADD:
      return addNode(doc, decode<GraphNodeAddArgs>(op));

    case GRAPH_NODE_REMOVE:
      return removeNode(doc, str(decode<IDArgs>(op).id));

    case GRAPH_NODE_SET_PARAMS:
      return setNodeParams(doc, decode<GraphNodeParamsArgs>(op));

    case GRAPH_NODE_SET_BYPASS: {
      const args = decode<GraphNodeBypassArgs>(op);
      const node = findNode(doc, str(args.id));
      const prev = node.bypass === true;
      setOmitEmpty(node, "bypass", args.bypass === true, false);
      return newOp(GRAPH_NODE_SET_BYPASS, { id: args.id, bypass: prev });
    }

    case GRAPH_NODE_RENAME: {
      const args = decode<GraphNodeRenameArgs>(op);
      const node = findNode(doc, str(args.id));
      const prev = str(node.title);
      setOmitEmpty(node, "title", str(args.title), "");
      return newOp(GRAPH_NODE_RENAME, { id: args.id, title: prev });
    }

    case GRAPH_EDGE_ADD:
      return addEdge(doc, decode<GraphEdgeAddArgs>(op));

    case GRAPH_EDGE_REMOVE:
      return removeEdge(doc, str(decode<IDArgs>(op).id));

    case CANVAS_NODE_MOVE:
      return moveCanvasNode(doc, decode<CanvasNodeMoveArgs>(op));

    case CANVAS_NODE_CLEAR:
      return clearCanvasNode(doc, str(decode<IDArgs>(op).id));

    case CLIP_ADD:
      return addClip(doc, decode<ClipAddArgs>(op));

    case CLIP_REMOVE:
      return removeClip(doc, str(decode<IDArgs>(op).id));

    case CLIP_MOVE:
      return moveClip(doc, decode<ClipMoveArgs>(op));

    case CLIP_UPDATE:
      return updateClip(doc, decode<ClipUpdateArgs>(op));

    case NOTES_ADD:
      return addNotes(doc, decode<NotesAddArgs>(op));

    case NOTES_REMOVE:
      return removeNotes(doc, decode<NotesRemoveArgs>(op));

    case NOTES_UPDATE:
      return updateNotes(doc, decode<NotesUpdateArgs>(op));

    case MARKER_ADD:
      return addMarker(doc, decode<MarkerAddArgs>(op));

    case MARKER_REMOVE:
      return removeMarker(doc, str(decode<IDArgs>(op).id));

    case OPS_BATCH: {
      const args = decode<BatchArgs>(op);
      const inner: Op[] = [];
      const subs = asList(args.ops);
      for (let i = 0; i < subs.length; i += 1) {
        try {
          inner.push(applyOne(doc, subs[i]));
        } catch (err) {
          fail(`nested op ${i} (${subs[i].op}): ${messageOf(err)}`);
        }
      }
      inner.reverse();
      const batch: BatchArgs = { ops: inner };
      // Label is omitempty on the wire.
      if (str(args.label) !== "") {
        batch.label = args.label;
      }
      return newOp(OPS_BATCH, batch);
    }

    default:
      return fail(`unknown operation ${q(String(op.op))}`);
  }
}

// --- tempo & meter -----------------------------------------------------------

function setTempoEvent(doc: StudioProject, event: StudioTempoEvent): Op {
  if (num(event?.bpm) <= 0) {
    fail(`bpm must be positive (got ${num(event?.bpm)})`);
  }
  const events = asList(doc.tempo_map);
  for (let i = 0; i < events.length; i += 1) {
    if (num(events[i].tick) === num(event.tick)) {
      const existing = events[i];
      events[i] = deepCopy(event);
      doc.tempo_map = events;
      return newOp(TEMPO_SET_EVENT, { event: existing });
    }
  }
  doc.tempo_map = insertSorted(events, deepCopy(event), (e) => num(e.tick));
  return newOp(TEMPO_REMOVE_EVENT, { tick: num(event.tick) });
}

function removeTempoEvent(doc: StudioProject, tick: number): Op {
  // The tempo at tick 0 defines the whole song's timebase; removing it would
  // leave the transport with no tempo at all.
  if (tick === 0) {
    fail("the tempo event at tick 0 cannot be removed");
  }
  const events = asList(doc.tempo_map);
  for (let i = 0; i < events.length; i += 1) {
    if (num(events[i].tick) === tick) {
      const existing = events[i];
      doc.tempo_map = removeAt(events, i);
      return newOp(TEMPO_SET_EVENT, { event: existing });
    }
  }
  return fail(`no tempo event at tick ${tick}`);
}

function setTimeSignature(doc: StudioProject, sig: StudioTimeSignature): Op {
  if (num(sig?.numerator) <= 0 || num(sig?.denominator) <= 0) {
    fail(
      `time signature must be positive (got ${num(sig?.numerator)}/${num(sig?.denominator)})`,
    );
  }
  if (num(sig.bar) < 1) {
    fail(`bar must be >= 1 (got ${num(sig.bar)})`);
  }
  const signatures = asList(doc.time_signatures);
  for (let i = 0; i < signatures.length; i += 1) {
    if (num(signatures[i].bar) === num(sig.bar)) {
      const existing = signatures[i];
      signatures[i] = deepCopy(sig);
      doc.time_signatures = signatures;
      return newOp(TIMESIG_SET_EVENT, { signature: existing });
    }
  }
  doc.time_signatures = insertSorted(signatures, deepCopy(sig), (s) =>
    num(s.bar),
  );
  return newOp(TIMESIG_REMOVE_EVENT, { bar: num(sig.bar) });
}

function removeTimeSignature(doc: StudioProject, bar: number): Op {
  if (bar === 1) {
    fail("the time signature at bar 1 cannot be removed");
  }
  const signatures = asList(doc.time_signatures);
  for (let i = 0; i < signatures.length; i += 1) {
    if (num(signatures[i].bar) === bar) {
      const existing = signatures[i];
      doc.time_signatures = removeAt(signatures, i);
      return newOp(TIMESIG_SET_EVENT, { signature: existing });
    }
  }
  return fail(`no time signature at bar ${bar}`);
}

// --- tracks ------------------------------------------------------------------

function addTrack(doc: StudioProject, args: TrackAddArgs): Op {
  const id = str(args.track?.id);
  if (indexOfTrack(doc, id) >= 0) {
    fail(`track ${q(id)} already exists`);
  }
  const tracks = asList(doc.tracks);
  let at = tracks.length;
  if (args.index !== undefined && args.index !== null) {
    at = args.index;
    if (at < 0 || at > tracks.length) {
      fail(`index ${at} out of range`);
    }
  }
  doc.tracks = insertAt(tracks, at, deepCopy(args.track));
  return newOp(TRACK_REMOVE, { id });
}

function removeTrack(doc: StudioProject, id: string): Op {
  const i = indexOfTrack(doc, id);
  if (i < 0) {
    fail(`no track ${q(id)}`);
  }
  // Clips reference tracks, so removing a track that still owns clips would
  // leave them dangling. The caller removes the clips first, in the same batch,
  // which keeps the inverse able to restore both.
  for (const clip of asList(doc.arrangement?.clips)) {
    if (str(clip.track_id) === id) {
      fail(`track ${q(id)} still has clips; remove them first`);
    }
  }
  for (const track of asList(doc.tracks)) {
    if (str(track.parent_id) === id) {
      fail(`track ${q(id)} still has children; reparent them first`);
    }
  }
  const tracks = asList(doc.tracks);
  const removed = tracks[i];
  doc.tracks = removeAt(tracks, i);
  return newOp(TRACK_ADD, { track: removed, index: i });
}

function updateTrack(doc: StudioProject, args: TrackUpdateArgs): Op {
  const id = str(args.id);
  const i = indexOfTrack(doc, id);
  if (i < 0) {
    fail(`no track ${q(id)}`);
  }
  const track = asList(doc.tracks)[i];
  // The inverse carries the previous value of exactly the fields this operation
  // touched, so undo restores the edit rather than the whole track.
  const inverse: TrackUpdateArgs = { id };

  if (args.name !== undefined) {
    inverse.name = str(track.name);
    track.name = args.name;
  }
  if (args.color !== undefined) {
    inverse.color = str(track.color);
    setOmitEmpty(track, "color", args.color, "");
  }
  if (args.height !== undefined) {
    inverse.height = num(track.height);
    setOmitEmpty(track, "height", args.height, 0);
  }
  if (args.collapsed !== undefined) {
    inverse.collapsed = track.collapsed === true;
    setOmitEmpty(track, "collapsed", args.collapsed === true, false);
  }
  if (args.armed !== undefined) {
    inverse.armed = track.armed === true;
    setOmitEmpty(track, "armed", args.armed === true, false);
  }
  if (args.monitor !== undefined) {
    inverse.monitor = track.monitor ?? "";
    setOmitEmpty(track, "monitor", args.monitor, "");
  }
  if (args.parent_id !== undefined) {
    inverse.parent_id = str(track.parent_id);
    setOmitEmpty(track, "parent_id", args.parent_id, "");
  }
  return newOp(TRACK_UPDATE, inverse);
}

function moveTrack(doc: StudioProject, args: MoveArgs): Op {
  const id = str(args.id);
  const from = indexOfTrack(doc, id);
  if (from < 0) {
    fail(`no track ${q(id)}`);
  }
  const tracks = asList(doc.tracks);
  const index = num(args.index);
  if (index < 0 || index >= tracks.length) {
    fail(`index ${index} out of range`);
  }
  const moved = tracks[from];
  doc.tracks = insertAt(removeAt(tracks, from), index, moved);
  return newOp(TRACK_MOVE, { id, index: from });
}

// --- graph -------------------------------------------------------------------

function addNode(doc: StudioProject, args: GraphNodeAddArgs): Op {
  const id = str(args.node?.id);
  if (indexOfNode(doc, id) >= 0) {
    fail(`node ${q(id)} already exists`);
  }
  const nodes = asList(doc.graph?.nodes);
  let at = nodes.length;
  if (args.index !== undefined && args.index !== null) {
    at = args.index;
    if (at < 0 || at > nodes.length) {
      fail(`index ${at} out of range`);
    }
  }
  doc.graph.nodes = insertAt(nodes, at, deepCopy(args.node));
  return newOp(GRAPH_NODE_REMOVE, { id });
}

function removeNode(doc: StudioProject, id: string): Op {
  const i = indexOfNode(doc, id);
  if (i < 0) {
    fail(`no node ${q(id)}`);
  }
  for (const edge of asList(doc.graph?.edges)) {
    if (str(edge.from?.node) === id || str(edge.to?.node) === id) {
      fail(`node ${q(id)} still has edges; remove them first`);
    }
  }
  for (const track of asList(doc.tracks)) {
    if (
      str(track.nodes?.input) === id ||
      str(track.nodes?.channel) === id ||
      str(track.nodes?.instrument) === id
    ) {
      fail(`node ${q(id)} is part of track ${q(str(track.id))}'s spine`);
    }
  }
  const nodes = asList(doc.graph.nodes);
  const removed = nodes[i];
  doc.graph.nodes = removeAt(nodes, i);
  return newOp(GRAPH_NODE_ADD, { node: removed, index: i });
}

function setNodeParams(doc: StudioProject, args: GraphNodeParamsArgs): Op {
  const node = findNode(doc, str(args.id));
  if (!node.params) {
    node.params = {};
  }
  // The inverse restores only the touched keys. A key that did not exist is
  // recorded as null so undo deletes it again rather than leaving it behind.
  const prev: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(args.params ?? {})) {
    prev[key] = key in node.params ? node.params[key] : null;
    if (value === null || value === undefined) {
      delete node.params[key];
      continue;
    }
    node.params[key] = deepCopy(value);
  }
  // An empty parameter set is omitted on the wire, so undoing the first patch
  // has to leave the node without a `params` key rather than with an empty one.
  if (Object.keys(node.params).length === 0) {
    delete node.params;
  }
  return newOp(GRAPH_NODE_SET_PARAMS, { id: args.id, params: prev });
}

function addEdge(doc: StudioProject, args: GraphEdgeAddArgs): Op {
  const id = str(args.edge?.id);
  if (indexOfEdge(doc, id) >= 0) {
    fail(`edge ${q(id)} already exists`);
  }
  const edges = asList(doc.graph?.edges);
  let at = edges.length;
  if (args.index !== undefined && args.index !== null) {
    at = args.index;
    if (at < 0 || at > edges.length) {
      fail(`index ${at} out of range`);
    }
  }
  doc.graph.edges = insertAt(edges, at, deepCopy(args.edge));
  return newOp(GRAPH_EDGE_REMOVE, { id });
}

function removeEdge(doc: StudioProject, id: string): Op {
  const i = indexOfEdge(doc, id);
  if (i < 0) {
    fail(`no edge ${q(id)}`);
  }
  const edges = asList(doc.graph.edges);
  const removed = edges[i];
  doc.graph.edges = removeAt(edges, i);
  return newOp(GRAPH_EDGE_ADD, { edge: removed, index: i });
}

function moveCanvasNode(doc: StudioProject, args: CanvasNodeMoveArgs): Op {
  const id = str(args.id);
  if (indexOfNode(doc, id) < 0) {
    fail(`no node ${q(id)}`);
  }
  if (!doc.canvas) {
    doc.canvas = { nodes: {} };
  }
  if (!doc.canvas.nodes) {
    doc.canvas.nodes = {};
  }
  const prev = doc.canvas.nodes[id];
  const entry: StudioCanvasNode =
    prev === undefined ? { x: 0, y: 0 } : { ...prev };
  entry.x = num(args.x);
  entry.y = num(args.y);
  doc.canvas.nodes[id] = entry;

  if (prev === undefined) {
    // Undo must restore "no recorded position". Moving back to the origin would
    // look right on screen but leave an entry behind, and the document would no
    // longer equal the one before the edit.
    return newOp(CANVAS_NODE_CLEAR, { id });
  }
  return newOp(CANVAS_NODE_MOVE, { id, x: num(prev.x), y: num(prev.y) });
}

function clearCanvasNode(doc: StudioProject, id: string): Op {
  const prev = doc.canvas?.nodes?.[id];
  if (prev === undefined) {
    fail(`no canvas entry for node ${q(id)}`);
  }
  delete doc.canvas.nodes[id];
  return newOp(CANVAS_NODE_MOVE, { id, x: num(prev.x), y: num(prev.y) });
}

// --- clips -------------------------------------------------------------------

function addClip(doc: StudioProject, args: ClipAddArgs): Op {
  const id = str(args.clip?.id);
  if (indexOfClip(doc, id) >= 0) {
    fail(`clip ${q(id)} already exists`);
  }
  const clips = asList(doc.arrangement?.clips);
  let at = clips.length;
  if (args.index !== undefined && args.index !== null) {
    at = args.index;
    if (at < 0 || at > clips.length) {
      fail(`index ${at} out of range`);
    }
  }
  doc.arrangement.clips = insertAt(clips, at, deepCopy(args.clip));
  return newOp(CLIP_REMOVE, { id });
}

function removeClip(doc: StudioProject, id: string): Op {
  const i = indexOfClip(doc, id);
  if (i < 0) {
    fail(`no clip ${q(id)}`);
  }
  const clips = asList(doc.arrangement.clips);
  const removed = clips[i];
  doc.arrangement.clips = removeAt(clips, i);
  return newOp(CLIP_ADD, { clip: removed, index: i });
}

function moveClip(doc: StudioProject, args: ClipMoveArgs): Op {
  const id = str(args.id);
  const i = indexOfClip(doc, id);
  if (i < 0) {
    fail(`no clip ${q(id)}`);
  }
  const clip = asList(doc.arrangement.clips)[i];
  const prev: ClipMoveArgs = { id, start_tick: num(clip.start_tick) };
  // track_id is omitempty on the wire.
  if (str(clip.track_id) !== "") {
    prev.track_id = clip.track_id;
  }

  if (num(args.start_tick) < 0) {
    fail("start_tick must not be negative");
  }
  clip.start_tick = num(args.start_tick);
  if (str(args.track_id) !== "") {
    clip.track_id = args.track_id as string;
  }
  return newOp(CLIP_MOVE, prev);
}

function updateClip(doc: StudioProject, args: ClipUpdateArgs): Op {
  const id = str(args.id);
  const i = indexOfClip(doc, id);
  if (i < 0) {
    fail(`no clip ${q(id)}`);
  }
  const clip = asList(doc.arrangement.clips)[i];
  const inverse: ClipUpdateArgs = { id };

  if (args.name !== undefined) {
    inverse.name = str(clip.name);
    setOmitEmpty(clip, "name", args.name, "");
  }
  if (args.color !== undefined) {
    inverse.color = str(clip.color);
    setOmitEmpty(clip, "color", args.color, "");
  }
  if (args.muted !== undefined) {
    inverse.muted = clip.muted === true;
    setOmitEmpty(clip, "muted", args.muted === true, false);
  }
  if (args.gain_db !== undefined) {
    inverse.gain_db = num(clip.gain_db);
    setOmitEmpty(clip, "gain_db", args.gain_db, 0);
  }
  if (args.length_tick !== undefined) {
    inverse.length_tick = num(clip.length_tick);
    clip.length_tick = args.length_tick;
  }
  if (args.offset_tick !== undefined) {
    inverse.offset_tick = num(clip.offset_tick);
    setOmitEmpty(clip, "offset_tick", args.offset_tick, 0);
  }
  if (args.fade_in !== undefined) {
    inverse.fade_in = num(clip.fade_in);
    setOmitEmpty(clip, "fade_in", args.fade_in, 0);
  }
  if (args.fade_out !== undefined) {
    inverse.fade_out = num(clip.fade_out);
    setOmitEmpty(clip, "fade_out", args.fade_out, 0);
  }
  return newOp(CLIP_UPDATE, inverse);
}

// --- notes -------------------------------------------------------------------

function midiClip(doc: StudioProject, clipID: string): StudioMIDIClip {
  const i = indexOfClip(doc, clipID);
  if (i < 0) {
    fail(`no clip ${q(clipID)}`);
  }
  const clip = asList(doc.arrangement.clips)[i];
  if (clip.kind !== "midi" || !clip.midi) {
    fail(`clip ${q(clipID)} is not a midi clip`);
  }
  return clip.midi;
}

function addNotes(doc: StudioProject, args: NotesAddArgs): Op {
  const clipID = str(args.clip_id);
  const midi = midiClip(doc, clipID);
  const existing = new Set<string>();
  for (const note of asList(midi.notes)) {
    existing.add(str(note.id));
  }
  const incoming = asList(args.notes);
  const ids: string[] = [];
  for (const note of incoming) {
    const id = str(note.id);
    if (existing.has(id)) {
      fail(`note ${q(id)} already exists in clip ${q(clipID)}`);
    }
    existing.add(id);
    ids.push(id);
  }

  let notes: StudioNote[] = [...asList(midi.notes)];
  const at = asList(args.at);
  if (at.length === 0) {
    notes = notes.concat(incoming.map((note) => deepCopy(note)));
  } else {
    if (at.length !== incoming.length) {
      fail(`at has ${at.length} entries for ${incoming.length} notes`);
    }
    // Ascending order so each recorded index still refers to the same slot once
    // the earlier notes have been put back.
    const order = incoming.map((_, i) => i);
    order.sort((a, b) => num(at[a]) - num(at[b]));
    for (const idx of order) {
      const index = num(at[idx]);
      if (index < 0 || index > notes.length) {
        fail(`note index ${index} out of range`);
      }
      notes = insertAt(notes, index, deepCopy(incoming[idx]));
    }
  }
  midi.notes = notes;
  return newOp(NOTES_REMOVE, { clip_id: clipID, ids });
}

function removeNotes(doc: StudioProject, args: NotesRemoveArgs): Op {
  const clipID = str(args.clip_id);
  const midi = midiClip(doc, clipID);
  const doomed = new Set<string>(asList(args.ids).map((id) => str(id)));

  const kept: StudioNote[] = [];
  const removed: StudioNote[] = [];
  const at: number[] = [];
  const notes = asList(midi.notes);
  for (let i = 0; i < notes.length; i += 1) {
    if (doomed.has(str(notes[i].id))) {
      removed.push(notes[i]);
      at.push(i);
      continue;
    }
    kept.push(notes[i]);
  }
  if (removed.length !== doomed.size) {
    fail(`clip ${q(clipID)} does not contain every note to remove`);
  }
  midi.notes = kept;

  const inverse: NotesAddArgs = { clip_id: clipID, notes: removed };
  // `at` is omitempty on the wire: an empty one means "append".
  if (at.length > 0) {
    inverse.at = at;
  }
  return newOp(NOTES_ADD, inverse);
}

function updateNotes(doc: StudioProject, args: NotesUpdateArgs): Op {
  const clipID = str(args.clip_id);
  const midi = midiClip(doc, clipID);
  const notes = asList(midi.notes);
  const index = new Map<string, number>();
  notes.forEach((note, i) => index.set(str(note.id), i));

  const inverse: NoteChange[] = [];
  for (const change of asList(args.notes)) {
    const id = str(change.id);
    const i = index.get(id);
    if (i === undefined) {
      fail(`no note ${q(id)} in clip ${q(clipID)}`);
    }
    const note = notes[i];
    const undo: NoteChange = { id };

    if (change.tick !== undefined) {
      undo.tick = num(note.tick);
      note.tick = change.tick;
    }
    if (change.length_tick !== undefined) {
      undo.length_tick = num(note.length_tick);
      note.length_tick = change.length_tick;
    }
    if (change.pitch !== undefined) {
      undo.pitch = num(note.pitch);
      note.pitch = change.pitch;
    }
    if (change.velocity !== undefined) {
      undo.velocity = num(note.velocity);
      note.velocity = change.velocity;
    }
    if (change.channel !== undefined) {
      undo.channel = num(note.channel);
      setOmitEmpty(note, "channel", change.channel, 0);
    }
    if (change.probability !== undefined) {
      undo.probability = num(note.probability);
      setOmitEmpty(note, "probability", change.probability, 0);
    }
    inverse.push(undo);
  }
  return newOp(NOTES_UPDATE, { clip_id: clipID, notes: inverse });
}

// --- markers -----------------------------------------------------------------

function addMarker(doc: StudioProject, args: MarkerAddArgs): Op {
  const id = str(args.marker?.id);
  const markers = asList(doc.arrangement?.markers);
  for (const marker of markers) {
    if (str(marker.id) === id) {
      fail(`marker ${q(id)} already exists`);
    }
  }
  let at = markers.length;
  if (args.index !== undefined && args.index !== null) {
    at = args.index;
    if (at < 0 || at > markers.length) {
      fail(`index ${at} out of range`);
    }
  }
  doc.arrangement.markers = insertAt(markers, at, deepCopy(args.marker));
  return newOp(MARKER_REMOVE, { id });
}

function removeMarker(doc: StudioProject, id: string): Op {
  const markers = asList(doc.arrangement?.markers);
  for (let i = 0; i < markers.length; i += 1) {
    if (str(markers[i].id) === id) {
      const marker: StudioMarker = markers[i];
      doc.arrangement.markers = removeAt(markers, i);
      return newOp(MARKER_ADD, { marker, index: i });
    }
  }
  return fail(`no marker ${q(id)}`);
}

// --- lookup helpers ----------------------------------------------------------

function findNode(doc: StudioProject, id: string): StudioGraphNode {
  const i = indexOfNode(doc, id);
  if (i < 0) {
    fail(`no node ${q(id)}`);
  }
  return asList(doc.graph.nodes)[i];
}

function indexOfTrack(doc: StudioProject, id: string): number {
  return indexByID<StudioTrack>(asList(doc.tracks), id);
}

function indexOfNode(doc: StudioProject, id: string): number {
  return indexByID<StudioGraphNode>(asList(doc.graph?.nodes), id);
}

function indexOfEdge(doc: StudioProject, id: string): number {
  return indexByID<StudioGraphEdge>(asList(doc.graph?.edges), id);
}

function indexOfClip(doc: StudioProject, id: string): number {
  return indexByID<StudioClip>(asList(doc.arrangement?.clips), id);
}

function indexByID<T extends { id?: string }>(items: T[], id: string): number {
  for (let i = 0; i < items.length; i += 1) {
    if (str(items[i].id) === id) {
      return i;
    }
  }
  return -1;
}
