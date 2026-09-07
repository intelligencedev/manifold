// TypeScript mirror of the Studio wire format.
//
// The Go types in internal/studio/model/document.go and the types here are two
// views of one JSON contract, so the field names stay snake_case exactly as the
// server emits them. Renaming on the client would mean a translation layer on
// every read and write, and the document is round-tripped verbatim by
// PUT /api/studio/projects/{id}.
//
// Structural rules that a type cannot express — cross-references, ordering,
// payload exclusivity, numeric ranges — live in model.Project.Validate
// (internal/studio/model/validate.go) and are noted in the doc comments below
// so the client can pre-empt a rejection rather than discover it as a 400.

/** Document format version. Bumped only for a breaking change. */
export const STUDIO_SCHEMA_VERSION = 1;

/** Timing resolution in ticks per quarter note. Fixed, not configurable. */
export const STUDIO_PPQ = 960;

/** How a tempo or automation value is reached from the previous event. */
export type StudioCurve = "step" | "linear";

/** Where a node executes: "rt" in the audio engine, "job" offline. */
export type StudioRealm = "rt" | "job";

/** Track classification. */
export type StudioTrackKind =
  | "instrument"
  | "audio"
  | "bus"
  | "return"
  | "master"
  | "folder";

/** Input monitoring behavior. */
export type StudioMonitorMode = "off" | "in" | "auto";

/** Distinguishes audio from MIDI regions. */
export type StudioClipKind = "audio" | "midi";

/**
 * How an audio clip follows the tempo map: "off" plays at the recorded rate,
 * "repitch" varispeeds, "offline" renders a derived asset (Phase 11).
 */
export type StudioStretchMode = "off" | "repitch" | "offline";

/** Classification of a referenced asset. */
export type StudioAssetKind =
  | "audio"
  | "midi"
  | "preset"
  | "ir"
  | "soundfont"
  | "sfz";

/** Project key, used for scale highlighting and to constrain generation. */
export interface StudioKey {
  /** Pitch class, 0 = C through 11 = B. Rejected outside 0..11. */
  root: number;
  /** Scale name, for example "major" or "minor". */
  scale: string;
}

/** Loop region, in ticks. */
export interface StudioLoop {
  /** Must not be negative. */
  start_tick: number;
  /** Must not be negative, and must not precede `start_tick` unless zero. */
  end_tick: number;
  enabled: boolean;
}

/** Project-wide playback and editing settings. */
export interface StudioSettings {
  /** One of 44100, 48000, 88200 or 96000. */
  sample_rate: number;
  /** Always {@link STUDIO_PPQ}; any other value is rejected. */
  ppq: number;
  key: StudioKey;
  loop: StudioLoop;
  /**
   * Hardware controller bindings.
   *
   * Song-level rather than a user preference: a mapping names a specific node
   * and parameter in this graph, so it means nothing in another song. Which
   * physical controller sends CC 74 is the user's business and belongs in
   * preferences; what CC 74 does *here* belongs to the song.
   */
  midi_map?: StudioMidiMapping[];
}

/** What a mapping drives. */
export type StudioMidiTarget =
  | { kind: "param"; node: string; param: string }
  | { kind: "transport"; action: "play" | "stop" | "record" };

/** One controller message bound to something it changes. */
export interface StudioMidiMapping {
  id: string;
  /** CC number, 0..127. */
  controller: number;
  /** Restricts the mapping to one channel; omit to accept any. */
  channel?: number;
  target: StudioMidiTarget;
  /**
   * Scales the controller's 0..127 into a range. Both absent means the
   * parameter's own declared range is used.
   */
  min?: number;
  max?: number;
}

/** Sets the tempo from a tick onward. */
export interface StudioTempoEvent {
  tick: number;
  /** Must be positive. */
  bpm: number;
  curve: StudioCurve;
}

/** Sets the meter from a bar onward. */
export interface StudioTimeSignature {
  bar: number;
  /** Must be positive. */
  numerator: number;
  /** Must be a power of two. */
  denominator: number;
}

/** The graph nodes forming a track's spine. */
export interface StudioTrackNodes {
  /** An io.track_in node id. Must resolve in `graph.nodes`. */
  input: string;
  /** Empty for audio, bus, return and folder tracks. */
  instrument?: string;
  /** A mix.channel node id. Must resolve in `graph.nodes`. */
  channel: string;
}

/** A hardware input selected for recording. */
export interface StudioTrackInput {
  device_id?: string;
  channels?: number[];
}

/**
 * A projection of a chain of graph nodes: the spine
 * io.track_in -> [midi.*] -> inst.* -> [fx.*] -> mix.channel -> bus|master.
 *
 * A folder track carries no signal and so has no spine; for every other kind
 * `nodes.input` and `nodes.channel` must resolve in `graph.nodes`.
 */
export interface StudioTrack {
  id: string;
  /** Must not be empty. */
  name: string;
  color?: string;
  kind: StudioTrackKind;
  /**
   * Names a folder track, or is absent for a top-level track. It may not be
   * the track's own id, and the referenced track must be of kind "folder".
   */
  parent_id?: string;
  nodes: StudioTrackNodes;

  height?: number;
  collapsed?: boolean;
  armed?: boolean;
  /**
   * Silences every track that is not soloed.
   *
   * On the track rather than the channel node because it is not a property a
   * channel can know about itself — it depends on whether any *other* track is
   * soloed. Mute has no field here: it is the channel node's own `mute`
   * parameter, since a track is a projection of its channel and the engine
   * already reads it.
   */
  solo?: boolean;
  monitor?: StudioMonitorMode;
  input?: StudioTrackInput;
}

/**
 * One node in the typed-port graph. `params` are declared by the node type's
 * manifest; `state` is an opaque per-node blob (sampler zones, sequencer
 * patterns, wavetables) that the document deliberately does not interpret.
 */
export interface StudioGraphNode {
  id: string;
  /** Node type identifier. Must not be empty. */
  type: string;
  title?: string;
  track_id?: string;
  params?: Record<string, unknown>;
  bypass?: boolean;
  /** Opaque; the shape is owned by the node type that wrote it. */
  state?: unknown;
  realm: StudioRealm;
}

/** One side of an edge. */
export interface StudioPort {
  /** Must resolve in `graph.nodes`. */
  node: string;
  /** Must not be empty. */
  port: string;
}

/**
 * A connection between two node ports. `amount` applies to
 * control-to-parameter edges, where it is the modulation depth.
 */
export interface StudioGraphEdge {
  id: string;
  from: StudioPort;
  to: StudioPort;
  amount?: number;
}

/** Repeats a clip's content within its length. */
export interface StudioClipLoop {
  /** Must be positive. */
  length_tick: number;
  enabled: boolean;
}

/** The audio payload of a clip. */
export interface StudioAudioClip {
  /** Must resolve in the document's `assets`. */
  asset_id: string;
  stretch: StudioStretchMode;
  /** Playback rate multiplier for repitch mode. */
  rate?: number;
  reverse?: boolean;
}

/** One MIDI note. Ticks are relative to the clip. */
export interface StudioNote {
  id: string;
  /** Must not be negative. */
  tick: number;
  /** Must be positive. */
  length_tick: number;
  /** 0..127. */
  pitch: number;
  /** 1..127; velocity 0 is note-off in MIDI and so is rejected. */
  velocity: number;

  release_velocity?: number;
  channel?: number;
  /**
   * Chance the note fires, 0..1. Absent (or zero) means unset, which is
   * treated as certain.
   */
  probability?: number;
}

/** One controller value at a tick. */
export interface StudioCCPoint {
  /** Must not be negative. */
  tick: number;
  /** 0..127. */
  value: number;
}

/** Continuous-controller points for one controller number. */
export interface StudioCCLane {
  /** 0..127. */
  controller: number;
  /** In ascending tick order. */
  points: StudioCCPoint[];
}

/** The MIDI payload of a clip. */
export interface StudioMIDIClip {
  notes: StudioNote[];
  cc?: StudioCCLane[];
}

/**
 * An audio or MIDI region on a track. Exactly one of `audio` or `midi` is set,
 * matching `kind`; carrying the other payload is rejected.
 */
export interface StudioClip {
  id: string;
  /** Must resolve in the document's `tracks`. */
  track_id: string;
  kind: StudioClipKind;

  /** Must not be negative. */
  start_tick: number;
  /** Must be positive. */
  length_tick: number;
  /** How far into the source material playback begins. Not negative. */
  offset_tick?: number;
  loop?: StudioClipLoop;

  name?: string;
  color?: string;
  muted?: boolean;

  gain_db?: number;
  /** Must not be negative. */
  fade_in?: number;
  /** Must not be negative. */
  fade_out?: number;

  audio?: StudioAudioClip;
  midi?: StudioMIDIClip;
}

/** A named position on the timeline. */
export interface StudioMarker {
  id: string;
  /** Must not be negative. */
  tick: number;
  name: string;
}

/** A named range, used for arrangement structure and as a render range. */
export interface StudioSection {
  id: string;
  /** Must not be negative. */
  start_tick: number;
  /** Must be positive. */
  length_tick: number;
  name: string;
  color?: string;
}

/** One automation value at a tick. */
export interface StudioAutomationPoint {
  /** Must not be negative. */
  tick: number;
  /** Normalized 0..1; the node manifest maps it onto the real range. */
  value: number;
  curve?: StudioCurve;
}

/**
 * Automation points for one node parameter over time. Values are normalized
 * 0..1 so a lane stays valid when a parameter's range changes.
 */
export interface StudioAutomationLane {
  id: string;
  /** When set, must resolve in the document's `tracks`. */
  track_id?: string;
  /** Must resolve in `graph.nodes`. */
  node_id: string;
  /** Must not be empty. */
  param: string;
  /** In ascending tick order. */
  points: StudioAutomationPoint[];
}

/**
 * A reference to a content-addressed asset held in the project directory. The
 * bytes live on disk; this is the document's view of them.
 */
export interface StudioAssetRef {
  id: string;
  /** Must not be empty. */
  sha256: string;
  kind: StudioAssetKind;
  mime?: string;
  name?: string;
  bytes?: number;

  duration_ms?: number;
  sample_rate?: number;
  channels?: number;

  /**
   * How a generated asset came to be, so an AI result can be traced back to
   * its prompt and provider. Opaque; the shape is owned by the provider.
   */
  provenance?: Record<string, unknown>;
}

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
 * Every key must name a node in `graph.nodes`.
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
  /** Always {@link STUDIO_SCHEMA_VERSION}; anything else is rejected. */
  schema: number;
  /** Matches ^[a-zA-Z0-9_-]+$. */
  id: string;
  /** Must not be empty. */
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

/**
 * Alias matching the Go type name (model.Project) for call sites that think in
 * terms of the document's own vocabulary. StudioDocument remains the name the
 * API layer and views use.
 */
export type StudioProject = StudioDocument;

/**
 * Field names of each mirrored type, keyed by the Go type name.
 *
 * This exists solely for the drift test in tests/studio/types.spec.ts: TS types
 * are erased at runtime, so the test compares this table against the generated
 * JSON Schema in docs/studio/schema/project.v1.json. A Go field added without a
 * TypeScript mirror fails there rather than silently going missing from the UI.
 * Keep each entry in sync with the interface directly above it.
 */
export const STUDIO_SCHEMA_FIELDS: Record<string, readonly string[]> = {
  Project: [
    "schema",
    "id",
    "name",
    "manifold_project_id",
    "settings",
    "tempo_map",
    "time_signatures",
    "tracks",
    "graph",
    "arrangement",
    "assets",
    "canvas",
    "meta",
  ],
  Settings: ["sample_rate", "ppq", "key", "loop", "midi_map"],
  MidiMapping: ["id", "controller", "channel", "target", "min", "max"],
  MidiTarget: ["kind", "node", "param", "action"],
  Key: ["root", "scale"],
  Loop: ["start_tick", "end_tick", "enabled"],
  TempoEvent: ["tick", "bpm", "curve"],
  TimeSignature: ["bar", "numerator", "denominator"],
  Track: [
    "id",
    "name",
    "color",
    "kind",
    "parent_id",
    "nodes",
    "height",
    "collapsed",
    "armed",
    "solo",
    "monitor",
    "input",
  ],
  TrackNodes: ["input", "instrument", "channel"],
  TrackInput: ["device_id", "channels"],
  Graph: ["nodes", "edges"],
  GraphNode: [
    "id",
    "type",
    "title",
    "track_id",
    "params",
    "bypass",
    "state",
    "realm",
  ],
  Port: ["node", "port"],
  GraphEdge: ["id", "from", "to", "amount"],
  Arrangement: ["clips", "markers", "sections", "automation"],
  Clip: [
    "id",
    "track_id",
    "kind",
    "start_tick",
    "length_tick",
    "offset_tick",
    "loop",
    "name",
    "color",
    "muted",
    "gain_db",
    "fade_in",
    "fade_out",
    "audio",
    "midi",
  ],
  ClipLoop: ["length_tick", "enabled"],
  AudioClip: ["asset_id", "stretch", "rate", "reverse"],
  MIDIClip: ["notes", "cc"],
  Note: [
    "id",
    "tick",
    "length_tick",
    "pitch",
    "velocity",
    "release_velocity",
    "channel",
    "probability",
  ],
  CCLane: ["controller", "points"],
  CCPoint: ["tick", "value"],
  Marker: ["id", "tick", "name"],
  Section: ["id", "start_tick", "length_tick", "name", "color"],
  AutomationLane: ["id", "track_id", "node_id", "param", "points"],
  AutomationPoint: ["tick", "value", "curve"],
  AssetRef: [
    "id",
    "sha256",
    "kind",
    "mime",
    "name",
    "bytes",
    "duration_ms",
    "sample_rate",
    "channels",
    "provenance",
  ],
  Canvas: ["nodes"],
  CanvasNode: ["x", "y", "w", "h", "collapsed"],
  Meta: ["version", "tags"],
};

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
