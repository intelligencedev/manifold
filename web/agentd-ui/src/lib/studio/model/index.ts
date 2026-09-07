/**
 * The Studio document model: the operation vocabulary and the rules a document
 * must satisfy.
 *
 * This is the TypeScript mirror of Go's `internal/studio/ops` and
 * `internal/studio/model`. Both are exercised by the shared fixtures in
 * `internal/studio/ops/testdata/`; see that directory's README before changing
 * any behavior here.
 */

export { applyOps } from "./apply";
export type { ApplyResult } from "./apply";

export { cloneList, cloneProject, deepCopy } from "./clone";

export { ID_PATTERN, validateProject } from "./validate";

export {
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
  OP_TYPES,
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

export type {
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
  OpType,
  RenameArgs,
  SettingsArgs,
  TempoEventArgs,
  TickArgs,
  TimeSignatureArgs,
  TrackAddArgs,
  TrackUpdateArgs,
} from "./ops";
