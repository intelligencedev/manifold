import type { EngineNode, ParamSpec } from "../core/node";

/**
 * The declaration of a node type.
 *
 * One manifest per type, declared once and used by everything: the compiler
 * reads the ports, the inspector renders the parameters, the graph canvas
 * colours the handles, and the agent catalogue is generated from it. A second
 * source of truth here would let the UI offer a parameter the engine does not
 * have.
 */
export interface NodeManifest {
  type: string;
  title: string;
  category: "gen" | "util" | "mix" | "inst" | "fx" | "mod" | "io";
  /** Audio input port names, in order. */
  inputs: string[];
  /** Audio output port names, in order. */
  outputs: string[];
  /** Channel count per output. */
  outputChannels: number[];
  params: ParamSpec[];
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
