import { computed, ref, shallowRef, watch, type Ref } from "vue";

import {
  AudioEngineHost,
  type EngineStatus,
  type MeterReading,
} from "@/lib/studio/engine/host/AudioEngineHost";
import { STUDIO_WORKLET_URL } from "@/lib/studio/engine/host/workletUrl";
import { nodeDefinition } from "@/lib/studio/engine/nodes";
import { silentChannels } from "@/lib/studio/graph/tracks";
import type { StudioDocument } from "@/types/studio";

export interface StudioEngineOptions {
  /** The open document, owned by the sync layer. */
  doc: Ref<StudioDocument | null>;
  /** Injected in tests, where no AudioContext exists. */
  createHost?: (
    options: ConstructorParameters<typeof AudioEngineHost>[0],
  ) => AudioEngineHost;
}

/**
 * Connects the document to the audio engine.
 *
 * The interesting problem here is what to send when the document changes.
 * Reloading the whole document rebuilds the program — allocating every buffer
 * and recreating every node — which is right when the graph's *shape* changes
 * and badly wrong when a fader moves: dragging one produces edits at pointer
 * rate, and rebuilding the graph sixty times a second would drop audio and
 * reset every filter's state while the user listens.
 *
 * So changes are classified. A different set of nodes, edges or node types is
 * structural and reloads; anything else is diffed down to the parameters that
 * actually changed and sent as individual values, which the engine applies
 * through its smoothing.
 */
export function createStudioEngine(options: StudioEngineOptions) {
  const status = ref<EngineStatus>("idle");
  const meters = shallowRef<Record<string, MeterReading>>({});
  const positionTick = ref(0);
  const playing = ref(false);
  const load = ref(0);
  const overruns = ref(0);
  const lastError = ref("");
  /** Node types in the document this build does not know about. */
  const unsupported = ref<string[]>([]);

  const create =
    options.createHost ?? ((hostOptions) => new AudioEngineHost(hostOptions));

  const host = create({
    workletUrl: STUDIO_WORKLET_URL,
    onStatus: (next) => {
      status.value = next;
    },
    onMeters: (values, tick, isPlaying) => {
      meters.value = values;
      // The worklet's position is authoritative: a clock on the main thread
      // would drift against the audio, and the playhead would slide out of
      // step with what is being heard.
      positionTick.value = tick;
      playing.value = isPlaying;
    },
    onStats: (nextLoad, nextOverruns) => {
      load.value = nextLoad;
      overruns.value = nextOverruns;
    },
    onLoaded: (unknownTypes) => {
      unsupported.value = unknownTypes;
      lastError.value = "";
    },
    onError: (message) => {
      lastError.value = message;
    },
  });

  /** The last document sent, for diffing parameters. */
  let sent: StudioDocument | null = null;
  /** The last solo state sent, so an unrelated edit does not resend it. */
  let sentSolo = "";

  watch(
    options.doc,
    (doc) => {
      if (!doc) {
        sent = null;
        return;
      }
      if (
        !sent ||
        doc.id !== sent.id ||
        structuralSignature(doc) !== structuralSignature(sent)
      ) {
        host.load(doc);
        sent = doc;
        // A rebuild recreates every node, and the worklet reapplies the solo it
        // already knows — but it only knows one that has been sent, so a first
        // load with a track already soloed has to send it.
        const silent = [...silentChannels(doc)].sort();
        sentSolo = silent.join(",");
        host.setSolo(silent);
        return;
      }
      for (const change of changedParams(sent, doc)) {
        host.setParam(change.nodeId, change.param, change.value);
      }
      if (playlistSignature(sent) !== playlistSignature(doc)) {
        host.setPlaylist(doc);
      }
      // Solo is resolved from the document and pushed as a result, because
      // whether a channel is silenced depends on every *other* track's state —
      // a question about the document that no node can answer about itself.
      const nextSolo = [...silentChannels(doc)].sort().join(",");
      if (nextSolo !== sentSolo) {
        host.setSolo(nextSolo ? nextSolo.split(",") : []);
        sentSolo = nextSolo;
      }

      // Tempo lives outside the graph but still reaches the engine.
      const previousTempo = sent.tempo_map?.[0]?.bpm;
      const nextTempo = doc.tempo_map?.[0]?.bpm;
      if (nextTempo !== undefined && nextTempo !== previousTempo) {
        host.setTempo(nextTempo);
      }
      const loop = doc.settings?.loop;
      const previousLoop = sent.settings?.loop;
      if (loop && !sameLoop(loop, previousLoop)) {
        host.setLoop(loop.start_tick, loop.end_tick, loop.enabled);
      }
      sent = doc;
    },
    { immediate: true },
  );

  /** Starts audio. Must be called from a user gesture. */
  async function start(): Promise<void> {
    await host.start();
    // A document opened before the first click is queued by the host; this
    // covers the case where the watcher never fired because nothing changed.
    if (!sent && options.doc.value) {
      host.load(options.doc.value);
      sent = options.doc.value;
    }
  }

  async function shutdown(): Promise<void> {
    await host.stop();
    sent = null;
  }

  function play(): void {
    host.play();
    // Optimistic so the button responds immediately; the worklet's next report
    // confirms or corrects it.
    playing.value = true;
  }

  function pause(): void {
    host.pause();
    playing.value = false;
  }

  function seek(tick: number): void {
    host.seek(tick);
    positionTick.value = tick;
  }

  /** Peak level of the master bus, for the transport meter. */
  const masterPeak = computed(() => {
    const master = meters.value.master;
    if (!master) return [0, 0];
    return master.peak;
  });

  return {
    status,
    meters,
    masterPeak,
    positionTick,
    playing,
    load,
    overruns,
    lastError,
    unsupported,
    isRunning: computed(() => status.value === "running"),
    start,
    shutdown,
    play,
    pause,
    seek,
    setParam: (nodeId: string, param: string, value: number) =>
      host.setParam(nodeId, param, value),
    setTempo: (bpm: number) => host.setTempo(bpm),
    setLoop: (startTick: number, endTick: number, enabled: boolean) =>
      host.setLoop(startTick, endTick, enabled),
  };
}

export type StudioEngine = ReturnType<typeof createStudioEngine>;

/**
 * Identifies the graph's shape.
 *
 * Constructor-only options, node state and modulation amounts must rebuild.
 * Numeric parameters remain on the smoothed, inexpensive live-update path.
 */
export function structuralSignature(doc: StudioDocument): string {
  const nodes = (doc.graph?.nodes ?? [])
    .map((node) =>
      JSON.stringify([
        node.id,
        node.type,
        node.realm,
        !!node.bypass,
        node.state,
        Object.entries(node.params ?? {})
          .filter(([, value]) => typeof value !== "number")
          .sort(([a], [b]) => a.localeCompare(b)),
      ]),
    )
    .sort()
    .join(",");
  const edges = (doc.graph?.edges ?? [])
    .map((edge) =>
      JSON.stringify([
        edge.from.node,
        edge.from.port,
        edge.to.node,
        edge.to.port,
        edge.amount ?? 1,
      ]),
    )
    .sort()
    .join(",");
  return `${nodes}|${edges}`;
}

/** All document inputs to playlist compilation, excluding presentation state. */
function playlistSignature(doc: StudioDocument): string {
  return JSON.stringify([
    doc.arrangement?.clips ?? [],
    (doc.tracks ?? []).map((track) => [
      track.id,
      track.nodes.input,
      track.nodes.instrument,
    ]),
  ]);
}

export interface ParamChange {
  nodeId: string;
  param: string;
  value: number;
}

/**
 * The numeric parameters that differ between two documents.
 *
 * Only numbers: a string parameter such as a waveform selection changes how the
 * node is built rather than a value it reads per block, so it belongs to the
 * structural path. Treating it as a live parameter would send a value the node
 * silently ignores, and the sound would not change until something else forced
 * a rebuild.
 */
export function changedParams(
  previous: StudioDocument,
  next: StudioDocument,
): ParamChange[] {
  const before = new Map(
    (previous.graph?.nodes ?? []).map((node) => [node.id, node.params ?? {}]),
  );
  const changes: ParamChange[] = [];

  for (const node of next.graph?.nodes ?? []) {
    const previousParams = before.get(node.id);
    if (!previousParams) continue;
    for (const [param, value] of Object.entries(node.params ?? {})) {
      if (typeof value !== "number") continue;
      if (previousParams[param] === value) continue;
      changes.push({ nodeId: node.id, param, value });
    }
    // Undoing the first edit can remove a parameter entirely. Restore its
    // manifest default rather than leaving the last explicit value sounding.
    for (const spec of nodeDefinition(node.type)?.manifest.params ?? []) {
      if (
        typeof previousParams[spec.name] === "number" &&
        !(spec.name in (node.params ?? {}))
      ) {
        changes.push({
          nodeId: node.id,
          param: spec.name,
          value: spec.default,
        });
      }
    }
  }
  return changes;
}

function sameLoop(
  a: { start_tick: number; end_tick: number; enabled: boolean },
  b?: { start_tick: number; end_tick: number; enabled: boolean },
): boolean {
  return (
    b !== undefined &&
    a.start_tick === b.start_tick &&
    a.end_tick === b.end_tick &&
    a.enabled === b.enabled
  );
}
