import type { EngineNode, OptionSpec, ParamSpec } from "../core/node";

export type { OptionSpec, ParamSpec };

/**
 * The declaration of a node type.
 *
 * One manifest per type, declared once and used by everything: the compiler
 * reads the ports, the inspector renders the parameters, the graph canvas
 * colours the handles, and the agent catalogue is generated from it. A second
 * source of truth here would let the UI offer a parameter the engine does not
 * have.
 */
/**
 * What a port carries.
 *
 * `audio` is a block of samples. `control` is a modulation signal — the same
 * shape, but read as a value rather than heard, and routed to a parameter
 * rather than to a bus. `event` is note and transport messages.
 *
 * The distinction is what lets the canvas refuse a wire before the engine has
 * to cope with it: patching an oscillator's output into a cutoff parameter is
 * meaningful, patching an LFO into a speaker is a mistake worth catching.
 */
export type PortKind = "audio" | "control" | "event";

/**
 * One port on a node.
 *
 * Replaces the parallel `outputs`/`outputChannels` arrays this manifest used to
 * carry. Two arrays indexed in lockstep is a standing invitation to misalign
 * them — add a port, forget the channel count, and the compiler allocates a
 * stereo buffer for a mono port with no error anywhere.
 */
export interface PortSpec {
  name: string;
  kind: PortKind;
  /**
   * Channels carried. Audio ports only; defaults to stereo.
   *
   * A mono port feeding a stereo bus is adapted by the compiler rather than
   * refused, because that is what a listener expects to happen.
   */
  channels?: number;
  description?: string;
}

/** An audio port. Stereo unless told otherwise. */
export function audioPort(name: string, channels = 2): PortSpec {
  return { name, kind: "audio", channels };
}

/** A control-rate modulation port. */
export function controlPort(name: string, description?: string): PortSpec {
  return { name, kind: "control", description };
}

/** A note and transport event port. */
export function eventPort(name: string, description?: string): PortSpec {
  return { name, kind: "event", description };
}

export interface NodeManifest {
  type: string;
  title: string;
  category: "gen" | "util" | "mix" | "inst" | "fx" | "mod" | "io";
  /** Input ports, in order. */
  inputs: PortSpec[];
  /** Output ports, in order. */
  outputs: PortSpec[];
  /** Continuous, smoothed, modulatable values. */
  params: ParamSpec[];
  /** Discrete choices. Changing one rebuilds the node. */
  options?: OptionSpec[];
  /** True for a node that reads the previous block to break a cycle. */
  breaksCycle?: boolean;
  description?: string;
}

/** What a node needs at construction. */
export interface NodeContext {
  sampleRate: number;
  /**
   * Deterministic seed for this node instance.
   *
   * Derived from the node's id rather than from a counter, so adding a node
   * does not change the noise every other node produces — which would make an
   * unrelated edit alter the rendering of the whole project.
   */
  seed: number;
  /** Initial parameter values from the document. */
  params: Record<string, unknown>;
  /** Opaque per-node state from the document. */
  state?: unknown;
}

export type NodeFactory = (context: NodeContext) => EngineNode;

export interface NodeDefinition {
  manifest: NodeManifest;
  create: NodeFactory;
}

const registry = new Map<string, NodeDefinition>();

/** Registers a node type. */
export function defineNode(definition: NodeDefinition): void {
  registry.set(definition.manifest.type, definition);
}

export function nodeDefinition(type: string): NodeDefinition | undefined {
  return registry.get(type);
}

/** Every registered type, sorted so the catalogue is stable. */
export function allNodeDefinitions(): NodeDefinition[] {
  return [...registry.values()].sort((a, b) =>
    a.manifest.type.localeCompare(b.manifest.type),
  );
}

/**
 * A stable seed for a node instance.
 *
 * FNV-1a over the id: cheap, deterministic, and spreads similar ids like
 * "osc-1" and "osc-2" far apart, so two noise generators added together do not
 * correlate into something that sounds like one louder generator.
 */
export function seedForNode(id: string): number {
  let hash = 0x811c9dc5;
  for (let i = 0; i < id.length; i++) {
    hash ^= id.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash >>> 0;
}

/** Reads a numeric parameter from a document's params object. */
export function numberParam(
  params: Record<string, unknown>,
  name: string,
  fallback: number,
): number {
  const value = params[name];
  return typeof value === "number" && Number.isFinite(value) ? value : fallback;
}

/** Reads a string parameter from a document's params object. */
export function stringParam(
  params: Record<string, unknown>,
  name: string,
  fallback: string,
): string {
  const value = params[name];
  return typeof value === "string" && value !== "" ? value : fallback;
}

/**
 * Ports that need a buffer, in declaration order.
 *
 * Audio and control both carry samples and so both need somewhere to put them;
 * the difference between them is what may connect to what, which is the
 * validator's business rather than the compiler's. Event ports are excluded
 * because events travel through the `EventQueue`, not through a buffer.
 */
export function signalPorts(ports: PortSpec[]): PortSpec[] {
  return ports.filter(
    (port) => port.kind === "audio" || port.kind === "control",
  );
}

export function signalPortNames(ports: PortSpec[]): string[] {
  return signalPorts(ports).map((port) => port.name);
}

/**
 * Channel counts, aligned with {@link signalPortNames}.
 *
 * Control signals are mono. A modulation source has one value at a time, and
 * allocating a stereo buffer for it would double the memory to carry a
 * duplicate.
 */
export function signalPortChannels(ports: PortSpec[]): number[] {
  return signalPorts(ports).map(
    (port) => port.channels ?? (port.kind === "control" ? 1 : 2),
  );
}

/** Names of the event ports, which carry queued messages rather than buffers. */
export function eventPortNames(ports: PortSpec[]): string[] {
  return ports.filter((port) => port.kind === "event").map((port) => port.name);
}

/** Looks up one port by name, whatever its kind. */
export function findPort(
  ports: PortSpec[],
  name: string,
): PortSpec | undefined {
  return ports.find((port) => port.name === name);
}
