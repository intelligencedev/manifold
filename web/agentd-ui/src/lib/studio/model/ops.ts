/**
 * The only vocabulary by which a Studio project document may be mutated.
 *
 * Every edit — a fader drag, a note drawn in the piano roll, an agent tool call,
 * an autosave, an undo — is one or more operations applied through
 * {@link applyOps}. That single path is what makes undo/redo, live multi-client
 * sync and headless agent editing the same code rather than three
 * implementations that must agree.
 *
 * This is the TypeScript mirror of Go's `internal/studio/ops`. Both reducers are
 * executed against the shared fixtures in `internal/studio/ops/testdata/`; see
 * that directory's README before changing anything here. A divergence between
 * the two would let an agent and a user produce different songs from the same
 * edit, so the fixtures — not either reducer — are the real contract.
 */

import type {
  StudioClip,
  StudioGraphEdge,
  StudioGraphNode,
  StudioLoop,
  StudioMarker,
  StudioMonitorMode,
  StudioNote,
  StudioSettings,
  StudioTempoEvent,
  StudioTimeSignature,
  StudioTrack,
} from "@/types/studio";

// ---------------------------------------------------------------------------
// Operation names.
//
// The values are dotted entity.verb strings and are part of the wire format;
// renaming one is a breaking change.
// ---------------------------------------------------------------------------

/** Project-level. */
export const PROJECT_RENAME = "project.rename";
export const PROJECT_SET_SETTINGS = "project.set_settings";

/** Tempo and meter. */
export const TEMPO_SET_EVENT = "tempo.set_event";
export const TEMPO_REMOVE_EVENT = "tempo.remove_event";
export const TIMESIG_SET_EVENT = "timesig.set_event";
export const TIMESIG_REMOVE_EVENT = "timesig.remove_event";
export const LOOP_SET = "loop.set";

/** Tracks. */
export const TRACK_ADD = "track.add";
export const TRACK_REMOVE = "track.remove";
export const TRACK_UPDATE = "track.update";
export const TRACK_MOVE = "track.move";

/** Graph. */
export const GRAPH_NODE_ADD = "graph.node.add";
export const GRAPH_NODE_REMOVE = "graph.node.remove";
export const GRAPH_NODE_SET_PARAMS = "graph.node.set_params";
export const GRAPH_NODE_SET_BYPASS = "graph.node.set_bypass";
export const GRAPH_NODE_RENAME = "graph.node.rename";
export const GRAPH_EDGE_ADD = "graph.edge.add";
export const GRAPH_EDGE_REMOVE = "graph.edge.remove";

/** Canvas (layout only; never affects sound). */
export const CANVAS_NODE_MOVE = "canvas.node.move";
/**
 * Removes a node's recorded position. It exists so undoing the first move of a
 * node restores "no recorded position" exactly, rather than leaving an entry at
 * the origin behind.
 */
export const CANVAS_NODE_CLEAR = "canvas.node.clear";

/** Clips. */
export const CLIP_ADD = "clip.add";
export const CLIP_REMOVE = "clip.remove";
export const CLIP_MOVE = "clip.move";
export const CLIP_UPDATE = "clip.update";

/** Notes. */
export const NOTES_ADD = "notes.add";
export const NOTES_REMOVE = "notes.remove";
export const NOTES_UPDATE = "notes.update";

/** Markers. */
export const MARKER_ADD = "marker.add";
export const MARKER_REMOVE = "marker.remove";

/** Composite. */
export const OPS_BATCH = "ops.batch";

/** Every operation name, in the order the Go constants declare them. */
export const OP_TYPES = [
  PROJECT_RENAME,
  PROJECT_SET_SETTINGS,
  TEMPO_SET_EVENT,
  TEMPO_REMOVE_EVENT,
  TIMESIG_SET_EVENT,
  TIMESIG_REMOVE_EVENT,
  LOOP_SET,
  TRACK_ADD,
  TRACK_REMOVE,
  TRACK_UPDATE,
  TRACK_MOVE,
  GRAPH_NODE_ADD,
  GRAPH_NODE_REMOVE,
  GRAPH_NODE_SET_PARAMS,
  GRAPH_NODE_SET_BYPASS,
  GRAPH_NODE_RENAME,
  GRAPH_EDGE_ADD,
  GRAPH_EDGE_REMOVE,
  CANVAS_NODE_MOVE,
  CANVAS_NODE_CLEAR,
  CLIP_ADD,
  CLIP_REMOVE,
  CLIP_MOVE,
  CLIP_UPDATE,
  NOTES_ADD,
  NOTES_REMOVE,
  NOTES_UPDATE,
  MARKER_ADD,
  MARKER_REMOVE,
  OPS_BATCH,
] as const;

/** Names an operation. */
export type OpType = (typeof OP_TYPES)[number];

/**
 * One operation: a type plus its arguments.
 *
 * Arguments stay opaque so the envelope can be decoded, logged and replayed
 * without every consumer needing to know every operation's shape. `op` is typed
 * as `string` rather than {@link OpType} because an envelope arriving from a
 * newer peer must be representable in order to be rejected — silently dropping
 * it would let that peer's edit vanish.
 */
export interface Op {
  op: OpType | string;
  args?: unknown;
}

/** Builds an operation. */
export function newOp(type: OpType, args?: unknown): Op {
  if (args === undefined || args === null) {
    return { op: type };
  }
  return { op: type, args };
}

// ---------------------------------------------------------------------------
// Argument shapes.
//
// Optional fields on the *Update shapes are deliberate: they distinguish "leave
// this field alone" from "set it to the zero value". A plain boolean could not
// express muting a clip versus not mentioning mute at all, and undo depends on
// that distinction.
// ---------------------------------------------------------------------------

export interface RenameArgs {
  name: string;
}

export interface SettingsArgs {
  settings: StudioSettings;
}

export interface TempoEventArgs {
  event: StudioTempoEvent;
}

export interface TickArgs {
  tick: number;
}

export interface TimeSignatureArgs {
  signature: StudioTimeSignature;
}

export interface BarArgs {
  bar: number;
}

export interface LoopArgs {
  loop: StudioLoop;
}

export interface TrackAddArgs {
  track: StudioTrack;
  /**
   * Where to insert. An absent index appends, which is what "add a track"
   * means; an explicit index is what undoing a removal needs.
   */
  index?: number;
}

export interface IDArgs {
  id: string;
}

export interface TrackUpdateArgs {
  id: string;
  name?: string;
  color?: string;
  height?: number;
  collapsed?: boolean;
  armed?: boolean;
  solo?: boolean;
  /** The empty string is the "no monitoring mode recorded" value, as in Go. */
  monitor?: StudioMonitorMode | "";
  parent_id?: string;
}

export interface MoveArgs {
  id: string;
  index: number;
}

export interface GraphNodeAddArgs {
  node: StudioGraphNode;
  index?: number;
}

export interface GraphNodeParamsArgs {
  id: string;
  /**
   * A partial patch: only the named parameters change, and a `null` value
   * deletes one. A full replacement would make a single knob turn carry the
   * whole parameter set into the undo history.
   */
  params: Record<string, unknown>;
}

export interface GraphNodeBypassArgs {
  id: string;
  bypass: boolean;
}

export interface GraphNodeRenameArgs {
  id: string;
  title: string;
}

export interface GraphEdgeAddArgs {
  edge: StudioGraphEdge;
  index?: number;
}

export interface CanvasNodeMoveArgs {
  id: string;
  x: number;
  y: number;
}

export interface ClipAddArgs {
  clip: StudioClip;
  index?: number;
}

export interface ClipMoveArgs {
  id: string;
  /** Moves the clip between tracks. Absent or empty leaves it where it is. */
  track_id?: string;
  start_tick: number;
}

export interface ClipUpdateArgs {
  id: string;
  name?: string;
  color?: string;
  muted?: boolean;
  gain_db?: number;
  length_tick?: number;
  offset_tick?: number;
  fade_in?: number;
  fade_out?: number;
}

export interface NotesAddArgs {
  clip_id: string;
  notes: StudioNote[];
  /**
   * The insertion index of each note in `notes`, and how undoing a removal puts
   * notes back where they were instead of appending them. Removed notes are
   * often non-contiguous, so this is per-note rather than a single block index.
   * Absent or empty means append, which is what drawing a note does.
   */
  at?: number[];
}

export interface NotesRemoveArgs {
  clip_id: string;
  ids: string[];
}

export interface NotesUpdateArgs {
  clip_id: string;
  notes: NoteChange[];
}

/**
 * Patches one note. Every field is optional so dragging a selection of notes
 * vertically records only the pitch change.
 */
export interface NoteChange {
  id: string;
  tick?: number;
  length_tick?: number;
  pitch?: number;
  velocity?: number;
  channel?: number;
  probability?: number;
}

export interface MarkerAddArgs {
  marker: StudioMarker;
  index?: number;
}

export interface BatchArgs {
  /** Names the batch in the undo history ("Move 12 notes"). */
  label?: string;
  ops: Op[];
}
