// TypeScript mirror of the Studio wire format.
//
// The Go types in internal/studio/model/document.go and the types here are two
// views of one JSON contract, so the field names stay snake_case exactly as the
// server emits them. Renaming on the client would mean a translation layer on
// every read and write, and the document is round-tripped verbatim by
// PUT /api/studio/projects/{id}.

/** Document format version. Bumped only for a breaking change. */
export const STUDIO_SCHEMA_VERSION = 1;

/** Timing resolution in ticks per quarter note. Fixed, not configurable. */
export const STUDIO_PPQ = 960;

/** How a tempo value is reached from the previous event. */
export type StudioCurve = "step" | "linear";

/** Project key, used for scale highlighting and to constrain generation. */
export interface StudioKey {
  /** Pitch class, 0 = C through 11 = B. */
  root: number;
  /** Scale name, for example "major" or "minor". */
  scale: string;
}

/** Loop region, in ticks. */
export interface StudioLoop {
  start_tick: number;
  end_tick: number;
  enabled: boolean;
}

/** Project-wide playback and editing settings. */
export interface StudioSettings {
  sample_rate: number;
  ppq: number;
  key: StudioKey;
  loop: StudioLoop;
}

/** Sets the tempo from a tick onward. */
export interface StudioTempoEvent {
  tick: number;
  bpm: number;
  curve: StudioCurve;
}

/** Sets the meter from a bar onward. */
export interface StudioTimeSignature {
  bar: number;
  numerator: number;
  denominator: number;
}

// TODO(studio/phase-1): the collections below are empty objects on the wire
// today. Phase 1 defines tracks, the node graph, the arrangement and assets
// along with the operation vocabulary that mutates them. They are declared as
// opaque records rather than guessed-at shapes so that nothing in the UI can
// come to depend on a field that Phase 1 has not agreed to yet.
type StudioPhase1Shape = Readonly<Record<string, unknown>>;

/** A projection of a chain of graph nodes. Filled in Phase 1. */
export type StudioTrack = StudioPhase1Shape;

/** One node in the typed-port graph. Filled in Phase 1. */
export type StudioGraphNode = StudioPhase1Shape;

/** A connection between two node ports. Filled in Phase 1. */
export type StudioGraphEdge = StudioPhase1Shape;

/** An audio or MIDI region on a track. Filled in Phase 1. */
export type StudioClip = StudioPhase1Shape;

/** A named position on the timeline. Filled in Phase 1. */
export type StudioMarker = StudioPhase1Shape;

/** A named range on the timeline. Filled in Phase 1. */
export type StudioSection = StudioPhase1Shape;

/** Automation points for one parameter. Filled in Phase 1. */
export type StudioAutomationLane = StudioPhase1Shape;

/** A reference to a content-addressed asset. Filled in Phase 1. */
export type StudioAssetRef = StudioPhase1Shape;

/** The typed-port node graph: the truth for signal flow and AI pipelines. */
export interface StudioGraph {
  nodes: StudioGraphNode[];
  edges: StudioGraphEdge[];
}

/** Clips, markers, sections and automation. */
export interface StudioArrangement {
  clips: StudioClip[];
  markers: StudioMarker[];
  sections: StudioSection[];
  automation: StudioAutomationLane[];
}

/** One node's on-screen placement in the graph editor. */
export interface StudioCanvasNode {
  x: number;
  y: number;
  w?: number;
  h?: number;
  collapsed?: boolean;
}

/**
 * Graph editor layout sidecar. It never affects what the project sounds like.
 */
export interface StudioCanvas {
  nodes: Record<string, StudioCanvasNode>;
}

/** Document bookkeeping. */
export interface StudioMeta {
  /**
   * Increments on every applied operation batch; the basis for optimistic
   * concurrency between clients and agents.
   */
  version: number;
  tags?: string[];
}

/** The canonical song document. */
export interface StudioDocument {
  schema: number;
  id: string;
  name: string;
  /**
   * Links to the owning Manifold project of kind "studio", which provides the
   * directory holding assets, renders and exports.
   */
  manifold_project_id: string;
  settings: StudioSettings;
  /** Ordered by tick; always defines a tempo at tick 0. */
  tempo_map: StudioTempoEvent[];
  /** Ordered by bar; always defines a signature at bar 1. */
  time_signatures: StudioTimeSignature[];
  tracks: StudioTrack[];
  graph: StudioGraph;
  arrangement: StudioArrangement;
  assets: StudioAssetRef[];
  canvas: StudioCanvas;
  meta: StudioMeta;
}

/** Host and configuration capabilities reported by GET /api/studio/status. */
export interface StudioGPUInfo {
  available: boolean;
  /** "metal" | "vulkan" | "dx12" | "gles" | "" */
  backend: string;
  adapter: string;
  software: boolean;
  /** Why the GPU is unavailable or was rejected. Empty when available. */
  reason: string;
}

export interface StudioStatus {
  enabled: boolean;
  default_export_format: string;
  export_formats: string[];
  ffmpeg_available: boolean;
  cross_origin_isolation: boolean;
  max_asset_bytes: number;
  upload_chunk_bytes: number;
  gpu: StudioGPUInfo;
}

/** A project row, without the document body. */
export interface StudioProjectSummary {
  id: string;
  name: string;
  manifold_project_id: string;
  /**
   * Storage version, bumped on every accepted write. Pass the value you loaded
   * back as `base_version` so a stale write is rejected with 409 rather than
   * silently overwriting someone else's edit.
   */
  version: number;
  created_at: string;
  updated_at: string;
}

/** A project row with its document. The summary fields stay top-level. */
export interface StudioProjectDetail extends StudioProjectSummary {
  document: StudioDocument;
}
