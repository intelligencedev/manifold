import {
  GRAPH_EDGE_ADD,
  GRAPH_NODE_ADD,
  GRAPH_NODE_REMOVE,
  GRAPH_EDGE_REMOVE,
  CANVAS_NODE_CLEAR,
  CANVAS_NODE_MOVE,
  TRACK_ADD,
  TRACK_REMOVE,
  TRACK_UPDATE,
  type Op,
} from "@/lib/studio/model";
import type { StudioProject, StudioTrack } from "@/types/studio";

import { newEdgeId, newNodeId } from "./ids";

/**
 * Creating and removing tracks.
 *
 * A track is not a thing in its own right — it is a *projection* of a chain of
 * graph nodes, and the document says so: a non-folder track's `nodes.input` and
 * `nodes.channel` must resolve in the graph or the document is invalid. So
 * adding a track means adding its nodes, wiring them, and adding the track that
 * names them, all in one batch. Anything less produces a document the validator
 * rejects, which means the whole batch is refused and the button appears to do
 * nothing.
 *
 * That is also why this is a pure function returning operations rather than a
 * method that mutates: the batch has to be atomic, and it has to be the same
 * batch an agent would send.
 */

/** The default spacing between a track's nodes on the canvas. */
const NODE_SPACING = 220;

export interface AddTrackOptions {
  name: string;
  /** Node type for the instrument, or omitted for an audio track. */
  instrument?: string;
  kind?: StudioTrack["kind"];
  color?: string;
  /** Where the track's spine is laid out. */
  at?: { x: number; y: number };
}

export interface AddTrackResult {
  ops: Op[];
  trackId: string;
  /** So the caller can arm the track and select its instrument. */
  nodes: { input: string; instrument?: string; channel: string };
}

/**
 * The master node a new track's channel should feed.
 *
 * Returns null when there is none, in which case the channel is left
 * unconnected rather than wired to something arbitrary — a track silently
 * routed into whatever node happened to be first is worse than one that is
 * visibly not plugged in.
 */
export function findMaster(doc: StudioProject): string | null {
  return (
    (doc.graph?.nodes ?? []).find((node) => node.type === "mix.master")?.id ??
    null
  );
}

export function addTrackOps(
  doc: StudioProject,
  options: AddTrackOptions,
): AddTrackResult {
  const taken = new Set<string>();
  const takenEdges = new Set<string>();

  const inputId = newNodeId(doc, "io.track_in", taken);
  taken.add(inputId);
  const channelId = newNodeId(doc, "mix.channel", taken);
  taken.add(channelId);

  const instrumentId = options.instrument
    ? newNodeId(doc, options.instrument, taken)
    : undefined;
  if (instrumentId) taken.add(instrumentId);

  const trackId = newTrackId(doc);
  const at = options.at ?? nextTrackPosition(doc);

  const ops: Op[] = [];
  const place = (id: string, column: number) => {
    ops.push({
      op: CANVAS_NODE_MOVE,
      args: { id, x: Math.round(at.x + column * NODE_SPACING), y: at.y },
    });
  };

  const node = (id: string, type: string) => ({
    op: GRAPH_NODE_ADD,
    args: { node: { id, type, realm: "rt" as const, track_id: trackId } },
  });

  ops.push(node(inputId, "io.track_in"));
  if (instrumentId && options.instrument) {
    ops.push(node(instrumentId, options.instrument));
  }
  ops.push(node(channelId, "mix.channel"));

  // Notes flow input → instrument; audio flows instrument → channel → master.
  if (instrumentId) {
    ops.push({
      op: GRAPH_EDGE_ADD,
      args: {
        edge: {
          id: newEdgeId(doc, takenEdges),
          from: { node: inputId, port: "out" },
          to: { node: instrumentId, port: "notes" },
        },
      },
    });
    takenEdges.add((ops.at(-1)!.args as { edge: { id: string } }).edge.id);

    ops.push({
      op: GRAPH_EDGE_ADD,
      args: {
        edge: {
          id: newEdgeId(doc, takenEdges),
          from: { node: instrumentId, port: "out" },
          to: { node: channelId, port: "in" },
        },
      },
    });
    takenEdges.add((ops.at(-1)!.args as { edge: { id: string } }).edge.id);
  }

  const master = findMaster(doc);
  if (master) {
    ops.push({
      op: GRAPH_EDGE_ADD,
      args: {
        edge: {
          id: newEdgeId(doc, takenEdges),
          from: { node: channelId, port: "out" },
          to: { node: master, port: "in" },
        },
      },
    });
  }

  place(inputId, 0);
  if (instrumentId) place(instrumentId, 1);
  place(channelId, instrumentId ? 2 : 1);

  // The track comes last, after the nodes it names exist. The document is only
  // validated once the whole batch has applied, but ordering it this way keeps
  // the batch readable as a story.
  ops.push({
    op: TRACK_ADD,
    args: {
      track: {
        id: trackId,
        name: options.name,
        kind: options.kind ?? (instrumentId ? "instrument" : "audio"),
        ...(options.color ? { color: options.color } : {}),
        nodes: {
          input: inputId,
          ...(instrumentId ? { instrument: instrumentId } : {}),
          channel: channelId,
        },
      },
    },
  });

  return {
    ops,
    trackId,
    nodes: { input: inputId, instrument: instrumentId, channel: channelId },
  };
}

/**
 * Removes a track and everything that belongs to it.
 *
 * The track's own nodes go with it. Leaving them would produce a graph full of
 * orphaned channels that still sum into the master, so deleting a track would
 * make no audible difference — which is not what deleting a track means.
 */
export function removeTrackOps(doc: StudioProject, trackId: string): Op[] {
  const track = (doc.tracks ?? []).find((entry) => entry.id === trackId);
  if (!track) return [];

  const doomed = new Set(
    (doc.graph?.nodes ?? [])
      .filter((node) => node.track_id === trackId)
      .map((node) => node.id),
  );
  // The spine is named by the track even if a node lost its track_id somehow.
  for (const id of [
    track.nodes?.input,
    track.nodes?.instrument,
    track.nodes?.channel,
  ]) {
    if (id) doomed.add(id);
  }

  const ops: Op[] = [];
  for (const edge of doc.graph?.edges ?? []) {
    if (doomed.has(edge.from.node) || doomed.has(edge.to.node)) {
      ops.push({ op: GRAPH_EDGE_REMOVE, args: { id: edge.id } });
    }
  }
  // The track goes before its nodes: a track naming a node that no longer
  // exists is invalid, and the document is checked once at the end of the batch.
  ops.push({ op: TRACK_REMOVE, args: { id: trackId } });

  for (const id of Object.keys(doc.canvas?.nodes ?? {})) {
    if (doomed.has(id)) ops.push({ op: CANVAS_NODE_CLEAR, args: { id } });
  }
  for (const node of doc.graph?.nodes ?? []) {
    if (doomed.has(node.id)) {
      ops.push({ op: GRAPH_NODE_REMOVE, args: { id: node.id } });
    }
  }
  return ops;
}

/**
 * Changes to one track's header fields.
 *
 * A patch keyed by id, not a whole replacement track: `track.update` records
 * the previous value of exactly the fields it touched, so undo restores the
 * edit rather than overwriting the track with whatever the caller happened to
 * be holding.
 */
export type TrackHeaderChanges = Pick<
  StudioTrack,
  "name" | "color" | "height" | "collapsed" | "armed" | "solo" | "monitor"
>;

export function updateTrackOps(
  doc: StudioProject,
  trackId: string,
  changes: Partial<TrackHeaderChanges>,
): Op[] {
  const track = (doc.tracks ?? []).find((entry) => entry.id === trackId);
  if (!track) return [];
  return [{ op: TRACK_UPDATE, args: { id: trackId, ...changes } }];
}

/**
 * Arms exactly one track for live input.
 *
 * One at a time, because the router has one target: arming a second track
 * without disarming the first would leave the older one armed in the document
 * and silent in practice, which is a disagreement the user cannot see.
 */
export function armTrackOps(doc: StudioProject, trackId: string | null): Op[] {
  const ops: Op[] = [];
  for (const track of doc.tracks ?? []) {
    const armed = track.id === trackId;
    if ((track.armed ?? false) === armed) continue;
    ops.push({ op: TRACK_UPDATE, args: { id: track.id, armed } });
  }
  return ops;
}

/**
 * Which channels solo has silenced.
 *
 * Solo only. A muted channel is already silent because `mix.channel` reads its
 * own `mute` parameter, and folding mute in here would mean the engine received
 * one answer for two independent switches — so un-soloing would un-mute, and
 * the mute button would appear to stop working whenever anything was soloed.
 *
 * Solo cannot live on the channel for the mirror-image reason: whether a
 * channel is silenced depends on whether any *other* track is soloed, which is
 * a question about the document that no node can answer about itself.
 */
export function silentChannels(doc: StudioProject): Set<string> {
  const tracks = doc.tracks ?? [];
  const anySolo = tracks.some((track) => track.solo === true);

  const silent = new Set<string>();
  if (!anySolo) return silent;

  for (const track of tracks) {
    const channel = track.nodes?.channel;
    if (channel && track.solo !== true) silent.add(channel);
  }
  return silent;
}

function newTrackId(doc: StudioProject): string {
  const used = new Set((doc.tracks ?? []).map((track) => track.id));
  for (let attempt = 0; attempt < 100; attempt++) {
    const id = `track-${Math.random().toString(36).slice(2, 8)}`;
    if (!used.has(id)) return id;
  }
  throw new Error("could not generate a unique track id");
}

/** Somewhere clear of the tracks already laid out. */
function nextTrackPosition(doc: StudioProject): { x: number; y: number } {
  let lowest = 0;
  for (const position of Object.values(doc.canvas?.nodes ?? {})) {
    lowest = Math.max(lowest, position.y + 120);
  }
  return { x: 0, y: lowest };
}
