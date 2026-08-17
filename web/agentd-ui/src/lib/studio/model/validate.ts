/**
 * Structural validation of a project document.
 *
 * This is the TypeScript mirror of `model.Project.Validate`
 * (internal/studio/model/document.go and validate.go). It exists here so the
 * reducer can hold itself to the same contract the server does: an operation
 * must never produce a document that later code has to defend against, and the
 * client should pre-empt a rejection rather than discover it as a 400.
 *
 * It reports the *first* problem, as a message, or `null` when the document is
 * sound. Absent fields are read as their Go zero value, because that is what the
 * server sees after decoding the same JSON.
 */

import { STUDIO_PPQ, STUDIO_SCHEMA_VERSION } from "@/types/studio";
import type {
  StudioArrangement,
  StudioAssetRef,
  StudioAutomationLane,
  StudioCCLane,
  StudioClip,
  StudioGraphEdge,
  StudioGraphNode,
  StudioNote,
  StudioProject,
  StudioSettings,
  StudioTempoEvent,
  StudioTimeSignature,
  StudioTrack,
} from "@/types/studio";

/**
 * Constrains project, graph, track, clip and note identifiers. They travel
 * through JSON, agent tool arguments and (for some) filesystem-adjacent code, so
 * they stay conservative rather than accepting arbitrary text.
 */
export const ID_PATTERN = /^[a-zA-Z0-9_-]+$/;

/** The rates the engine will run at. */
const SUPPORTED_SAMPLE_RATES = [44100, 48000, 88200, 96000];

const TRACK_KINDS = [
  "instrument",
  "audio",
  "bus",
  "return",
  "master",
  "folder",
];
const MONITOR_MODES = ["", "off", "in", "auto"];
const ASSET_KINDS = ["audio", "midi", "preset", "ir", "soundfont", "sfz"];
const STRETCH_MODES = ["off", "repitch", "offline"];
const CURVES = ["", "step", "linear"];

/** Reads a possibly-absent number as Go would after decoding: zero. */
function num(value: number | undefined | null): number {
  return typeof value === "number" ? value : 0;
}

/** Reads a possibly-absent string as Go would after decoding: empty. */
function str(value: string | undefined | null): string {
  return typeof value === "string" ? value : "";
}

/** Reads a possibly-absent list as Go would after decoding: empty. */
function list<T>(value: T[] | undefined | null): T[] {
  return Array.isArray(value) ? value : [];
}

/** Quotes a value the way Go's %q does for the messages below. */
function q(value: string): string {
  return JSON.stringify(value);
}

/**
 * Reports the first structural problem with the document, or `null` when it is
 * sound. It is total: every stored or submitted document passes through it, so a
 * malformed document cannot reach the engine or the reducer.
 */
export function validateProject(project: StudioProject): string | null {
  if (num(project.schema) !== STUDIO_SCHEMA_VERSION) {
    return `schema must be ${STUDIO_SCHEMA_VERSION} (got ${num(project.schema)})`;
  }
  const id = str(project.id);
  if (id === "" || !ID_PATTERN.test(id)) {
    return `id must match ${ID_PATTERN.source} (got ${q(id)})`;
  }
  if (str(project.name) === "") {
    return "name must not be empty";
  }
  const settings = validateSettings(project.settings);
  if (settings !== null) {
    return settings;
  }
  const tempo = validateTempoMap(list(project.tempo_map));
  if (tempo !== null) {
    return tempo;
  }
  const meter = validateTimeSignatures(list(project.time_signatures));
  if (meter !== null) {
    return meter;
  }
  return validateStructure(project);
}

function validateSettings(settings: StudioSettings | undefined): string | null {
  const rate = num(settings?.sample_rate);
  if (!SUPPORTED_SAMPLE_RATES.includes(rate)) {
    return `settings.sample_rate must be 44100, 48000, 88200 or 96000 (got ${rate})`;
  }
  const ppq = num(settings?.ppq);
  if (ppq !== STUDIO_PPQ) {
    return `settings.ppq must be ${STUDIO_PPQ} (got ${ppq})`;
  }
  const root = num(settings?.key?.root);
  if (root < 0 || root > 11) {
    return `settings.key.root must be 0..11 (got ${root})`;
  }
  const start = num(settings?.loop?.start_tick);
  const end = num(settings?.loop?.end_tick);
  if (start < 0 || end < 0) {
    return "settings.loop ticks must not be negative";
  }
  if (end !== 0 && end < start) {
    return "settings.loop end_tick must not precede start_tick";
  }
  return null;
}

function validateTempoMap(events: StudioTempoEvent[]): string | null {
  if (events.length === 0) {
    return "tempo_map must contain at least one event";
  }
  if (num(events[0].tick) !== 0) {
    return "tempo_map must define a tempo at tick 0";
  }
  for (let i = 0; i < events.length; i += 1) {
    const event = events[i];
    if (num(event.bpm) <= 0) {
      return `tempo_map[${i}].bpm must be positive (got ${num(event.bpm)})`;
    }
    if (event.curve !== "step" && event.curve !== "linear") {
      return `tempo_map[${i}].curve must be step or linear (got ${q(str(event.curve))})`;
    }
    if (i > 0 && num(event.tick) <= num(events[i - 1].tick)) {
      return `tempo_map ticks must be in ascending order (index ${i})`;
    }
  }
  return null;
}

function validateTimeSignatures(
  signatures: StudioTimeSignature[],
): string | null {
  if (signatures.length === 0) {
    return "time_signatures must contain at least one entry";
  }
  if (num(signatures[0].bar) !== 1) {
    return "time_signatures must define a signature at bar 1";
  }
  for (let i = 0; i < signatures.length; i += 1) {
    const sig = signatures[i];
    const numerator = num(sig.numerator);
    const denominator = num(sig.denominator);
    if (numerator <= 0) {
      return `time_signatures[${i}].numerator must be positive (got ${numerator})`;
    }
    if (denominator <= 0 || (denominator & (denominator - 1)) !== 0) {
      return `time_signatures[${i}].denominator must be a power of two (got ${denominator})`;
    }
    if (i > 0 && num(sig.bar) <= num(signatures[i - 1].bar)) {
      return `time_signatures bars must be in ascending order (index ${i})`;
    }
  }
  return null;
}

/**
 * Checks the parts of the document that reference each other.
 *
 * The order matters: identifier sets are built first, then every reference is
 * resolved against them. A dangling reference is the failure mode that produces
 * the most confusing downstream symptoms — a clip on a missing track simply does
 * not render, with nothing to indicate why — so it is rejected at the door.
 */
function validateStructure(project: StudioProject): string | null {
  const nodes = new Map<string, StudioGraphNode>();
  const nodeProblem = collectNodeIDs(list(project.graph?.nodes), nodes);
  if (nodeProblem !== null) {
    return nodeProblem;
  }
  const tracks = new Map<string, StudioTrack>();
  const trackProblem = collectTrackIDs(list(project.tracks), tracks);
  if (trackProblem !== null) {
    return trackProblem;
  }
  const assets = new Set<string>();
  const assetProblem = collectAssetIDs(list(project.assets), assets);
  if (assetProblem !== null) {
    return assetProblem;
  }

  const arrangement: StudioArrangement | undefined = project.arrangement;
  const checks = [
    () => validateTracks(list(project.tracks), tracks, nodes),
    () => validateEdges(list(project.graph?.edges), nodes),
    () => validateClips(list(arrangement?.clips), tracks, assets),
    () => validateAutomation(list(arrangement?.automation), tracks, nodes),
    () => validateMarkersAndSections(arrangement),
  ];
  for (const check of checks) {
    const problem = check();
    if (problem !== null) {
      return problem;
    }
  }

  for (const nodeID of Object.keys(project.canvas?.nodes ?? {})) {
    if (!nodes.has(nodeID)) {
      return `canvas references unknown node ${q(nodeID)}`;
    }
  }
  return null;
}

function collectNodeIDs(
  nodes: StudioGraphNode[],
  out: Map<string, StudioGraphNode>,
): string | null {
  for (let i = 0; i < nodes.length; i += 1) {
    const node = nodes[i];
    const id = str(node.id);
    if (!ID_PATTERN.test(id)) {
      return `graph.nodes[${i}].id must match ${ID_PATTERN.source} (got ${q(id)})`;
    }
    if (out.has(id)) {
      return `graph.nodes[${i}].id ${q(id)} is duplicate`;
    }
    if (str(node.type) === "") {
      return `graph.nodes[${i}].type is required`;
    }
    if (node.realm !== "rt" && node.realm !== "job") {
      return `graph.nodes[${i}].realm must be rt or job (got ${q(str(node.realm))})`;
    }
    out.set(id, node);
  }
  return null;
}

function collectTrackIDs(
  tracks: StudioTrack[],
  out: Map<string, StudioTrack>,
): string | null {
  for (let i = 0; i < tracks.length; i += 1) {
    const id = str(tracks[i].id);
    if (!ID_PATTERN.test(id)) {
      return `tracks[${i}].id must match ${ID_PATTERN.source} (got ${q(id)})`;
    }
    if (out.has(id)) {
      return `tracks[${i}].id ${q(id)} is duplicate`;
    }
    out.set(id, tracks[i]);
  }
  return null;
}

function collectAssetIDs(
  assets: StudioAssetRef[],
  out: Set<string>,
): string | null {
  for (let i = 0; i < assets.length; i += 1) {
    const asset = assets[i];
    const id = str(asset.id);
    if (id === "") {
      return `assets[${i}].id is required`;
    }
    if (out.has(id)) {
      return `assets[${i}].id ${q(id)} is duplicate`;
    }
    if (str(asset.sha256) === "") {
      return `assets[${i}].sha256 is required`;
    }
    if (!ASSET_KINDS.includes(str(asset.kind))) {
      return `assets[${i}].kind ${q(str(asset.kind))} is unknown`;
    }
    out.add(id);
  }
  return null;
}

function validateTracks(
  tracks: StudioTrack[],
  trackIDs: Map<string, StudioTrack>,
  nodeIDs: Map<string, StudioGraphNode>,
): string | null {
  for (let i = 0; i < tracks.length; i += 1) {
    const track = tracks[i];
    if (str(track.name) === "") {
      return `tracks[${i}].name is required`;
    }
    if (!TRACK_KINDS.includes(str(track.kind))) {
      return `tracks[${i}].kind ${q(str(track.kind))} is unknown`;
    }
    if (!MONITOR_MODES.includes(str(track.monitor))) {
      return `tracks[${i}].monitor ${q(str(track.monitor))} is unknown`;
    }

    const parentID = str(track.parent_id);
    if (parentID !== "") {
      if (parentID === str(track.id)) {
        return `tracks[${i}] ${q(str(track.id))} is its own parent`;
      }
      const parent = trackIDs.get(parentID);
      if (!parent) {
        return `tracks[${i}].parent_id references unknown track ${q(parentID)}`;
      }
      if (str(parent.kind) !== "folder") {
        return `tracks[${i}].parent_id ${q(parentID)} is not a folder track`;
      }
    }

    // A folder groups other tracks and carries no signal, so it has no spine.
    if (str(track.kind) === "folder") {
      continue;
    }
    const input = str(track.nodes?.input);
    if (!nodeIDs.has(input)) {
      return `tracks[${i}].nodes.input references unknown node ${q(input)}`;
    }
    const channel = str(track.nodes?.channel);
    if (!nodeIDs.has(channel)) {
      return `tracks[${i}].nodes.channel references unknown node ${q(channel)}`;
    }
    const instrument = str(track.nodes?.instrument);
    if (instrument !== "" && !nodeIDs.has(instrument)) {
      return `tracks[${i}].nodes.instrument references unknown node ${q(instrument)}`;
    }
  }
  return null;
}

function validateEdges(
  edges: StudioGraphEdge[],
  nodeIDs: Map<string, StudioGraphNode>,
): string | null {
  const seen = new Set<string>();
  for (let i = 0; i < edges.length; i += 1) {
    const edge = edges[i];
    const id = str(edge.id);
    if (id === "") {
      return `graph.edges[${i}].id is required`;
    }
    if (seen.has(id)) {
      return `graph.edges[${i}].id ${q(id)} is duplicate`;
    }
    seen.add(id);

    if (!nodeIDs.has(str(edge.from?.node))) {
      return `graph.edges[${i}].from references unknown node ${q(str(edge.from?.node))}`;
    }
    if (!nodeIDs.has(str(edge.to?.node))) {
      return `graph.edges[${i}].to references unknown node ${q(str(edge.to?.node))}`;
    }
    if (str(edge.from?.port) === "" || str(edge.to?.port) === "") {
      return `graph.edges[${i}] must name both ports`;
    }
  }
  return null;
}

function validateClips(
  clips: StudioClip[],
  trackIDs: Map<string, StudioTrack>,
  assetIDs: Set<string>,
): string | null {
  const seen = new Set<string>();
  for (let i = 0; i < clips.length; i += 1) {
    const clip = clips[i];
    const id = str(clip.id);
    if (!ID_PATTERN.test(id)) {
      return `arrangement.clips[${i}].id must match ${ID_PATTERN.source} (got ${q(id)})`;
    }
    if (seen.has(id)) {
      return `arrangement.clips[${i}].id ${q(id)} is duplicate`;
    }
    seen.add(id);

    if (!trackIDs.has(str(clip.track_id))) {
      return `arrangement.clips[${i}] references unknown track ${q(str(clip.track_id))}`;
    }
    if (num(clip.start_tick) < 0) {
      return `arrangement.clips[${i}].start_tick must not be negative`;
    }
    if (num(clip.length_tick) <= 0) {
      return `arrangement.clips[${i}].length_tick must be positive`;
    }
    if (num(clip.offset_tick) < 0) {
      return `arrangement.clips[${i}].offset_tick must not be negative`;
    }
    if (num(clip.fade_in) < 0 || num(clip.fade_out) < 0) {
      return `arrangement.clips[${i}] fades must not be negative`;
    }
    if (clip.loop && num(clip.loop.length_tick) <= 0) {
      return `arrangement.clips[${i}].loop.length_tick must be positive`;
    }

    if (clip.kind === "audio") {
      if (!clip.audio) {
        return `arrangement.clips[${i}] is kind audio but has no audio payload`;
      }
      if (clip.midi) {
        return `arrangement.clips[${i}] is kind audio but carries a midi payload`;
      }
      if (!assetIDs.has(str(clip.audio.asset_id))) {
        return `arrangement.clips[${i}].audio references unknown asset ${q(str(clip.audio.asset_id))}`;
      }
      if (!STRETCH_MODES.includes(str(clip.audio.stretch))) {
        return `arrangement.clips[${i}].audio.stretch ${q(str(clip.audio.stretch))} is unknown`;
      }
    } else if (clip.kind === "midi") {
      if (!clip.midi) {
        return `arrangement.clips[${i}] is kind midi but has no midi payload`;
      }
      if (clip.audio) {
        return `arrangement.clips[${i}] is kind midi but carries an audio payload`;
      }
      const notes = validateNotes(i, list(clip.midi.notes));
      if (notes !== null) {
        return notes;
      }
      const cc = validateCC(i, list(clip.midi.cc));
      if (cc !== null) {
        return cc;
      }
    } else {
      return `arrangement.clips[${i}].kind ${q(str(clip.kind))} is unknown`;
    }
  }
  return null;
}

function validateNotes(clipIndex: number, notes: StudioNote[]): string | null {
  const seen = new Set<string>();
  for (let j = 0; j < notes.length; j += 1) {
    const note = notes[j];
    const id = str(note.id);
    if (id === "") {
      return `arrangement.clips[${clipIndex}].midi.notes[${j}].id is required`;
    }
    if (seen.has(id)) {
      return `arrangement.clips[${clipIndex}].midi.notes[${j}].id ${q(id)} is duplicate`;
    }
    seen.add(id);

    if (num(note.tick) < 0) {
      return `arrangement.clips[${clipIndex}].midi.notes[${j}].tick must not be negative`;
    }
    if (num(note.length_tick) <= 0) {
      return `arrangement.clips[${clipIndex}].midi.notes[${j}].length_tick must be positive`;
    }
    if (num(note.pitch) < 0 || num(note.pitch) > 127) {
      return `arrangement.clips[${clipIndex}].midi.notes[${j}].pitch must be 0..127 (got ${num(note.pitch)})`;
    }
    // Velocity 0 is note-off in MIDI, so a stored note carrying it would be
    // silently inaudible rather than merely quiet.
    if (num(note.velocity) < 1 || num(note.velocity) > 127) {
      return `arrangement.clips[${clipIndex}].midi.notes[${j}].velocity must be 1..127 (got ${num(note.velocity)})`;
    }
    if (num(note.probability) < 0 || num(note.probability) > 1) {
      return `arrangement.clips[${clipIndex}].midi.notes[${j}].probability must be 0..1`;
    }
  }
  return null;
}

function validateCC(clipIndex: number, lanes: StudioCCLane[]): string | null {
  for (let j = 0; j < lanes.length; j += 1) {
    const lane = lanes[j];
    if (num(lane.controller) < 0 || num(lane.controller) > 127) {
      return `arrangement.clips[${clipIndex}].midi.cc[${j}].controller must be 0..127`;
    }
    const points = list(lane.points);
    for (let k = 0; k < points.length; k += 1) {
      const point = points[k];
      if (num(point.tick) < 0) {
        return `arrangement.clips[${clipIndex}].midi.cc[${j}].points[${k}].tick must not be negative`;
      }
      if (num(point.value) < 0 || num(point.value) > 127) {
        return `arrangement.clips[${clipIndex}].midi.cc[${j}].points[${k}].value must be 0..127`;
      }
      if (k > 0 && num(point.tick) < num(points[k - 1].tick)) {
        return `arrangement.clips[${clipIndex}].midi.cc[${j}] points must be in ascending tick order`;
      }
    }
  }
  return null;
}

function validateAutomation(
  lanes: StudioAutomationLane[],
  trackIDs: Map<string, StudioTrack>,
  nodeIDs: Map<string, StudioGraphNode>,
): string | null {
  const seen = new Set<string>();
  for (let i = 0; i < lanes.length; i += 1) {
    const lane = lanes[i];
    const id = str(lane.id);
    if (id === "") {
      return `arrangement.automation[${i}].id is required`;
    }
    if (seen.has(id)) {
      return `arrangement.automation[${i}].id ${q(id)} is duplicate`;
    }
    seen.add(id);

    if (!nodeIDs.has(str(lane.node_id))) {
      return `arrangement.automation[${i}] references unknown node ${q(str(lane.node_id))}`;
    }
    if (str(lane.param) === "") {
      return `arrangement.automation[${i}].param is required`;
    }
    const trackID = str(lane.track_id);
    if (trackID !== "" && !trackIDs.has(trackID)) {
      return `arrangement.automation[${i}] references unknown track ${q(trackID)}`;
    }
    const points = list(lane.points);
    for (let j = 0; j < points.length; j += 1) {
      const point = points[j];
      if (num(point.tick) < 0) {
        return `arrangement.automation[${i}].points[${j}].tick must not be negative`;
      }
      // Values are normalized; the node manifest maps them onto the parameter's
      // real range, so a lane survives a range change.
      if (num(point.value) < 0 || num(point.value) > 1) {
        return `arrangement.automation[${i}].points[${j}].value must be 0..1 (got ${num(point.value)})`;
      }
      if (!CURVES.includes(str(point.curve))) {
        return `arrangement.automation[${i}].points[${j}].curve ${q(str(point.curve))} is unknown`;
      }
      if (j > 0 && num(point.tick) <= num(points[j - 1].tick)) {
        return `arrangement.automation[${i}].points must be in ascending tick order (index ${j})`;
      }
    }
  }
  return null;
}

function validateMarkersAndSections(
  arrangement: StudioArrangement | undefined,
): string | null {
  const markers = list(arrangement?.markers);
  const seen = new Set<string>();
  for (let i = 0; i < markers.length; i += 1) {
    const marker = markers[i];
    const id = str(marker.id);
    if (id === "") {
      return `arrangement.markers[${i}].id is required`;
    }
    if (seen.has(id)) {
      return `arrangement.markers[${i}].id ${q(id)} is duplicate`;
    }
    seen.add(id);
    if (num(marker.tick) < 0) {
      return `arrangement.markers[${i}].tick must not be negative`;
    }
  }

  const sections = list(arrangement?.sections);
  const sectionIDs = new Set<string>();
  for (let i = 0; i < sections.length; i += 1) {
    const section = sections[i];
    const id = str(section.id);
    if (id === "") {
      return `arrangement.sections[${i}].id is required`;
    }
    if (sectionIDs.has(id)) {
      return `arrangement.sections[${i}].id ${q(id)} is duplicate`;
    }
    sectionIDs.add(id);
    if (num(section.start_tick) < 0) {
      return `arrangement.sections[${i}].start_tick must not be negative`;
    }
    if (num(section.length_tick) <= 0) {
      return `arrangement.sections[${i}].length_tick must be positive`;
    }
  }
  return null;
}
