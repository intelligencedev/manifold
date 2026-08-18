import {
  CompileError,
  compile,
  type CompileEdge,
  type CompileGraph,
  type CompileNode,
  type Program,
} from "./core/compile";
import type { EngineNode } from "./core/node";
import "./nodes/gen";
import "./nodes/mix";
import "./nodes/util";
import {
  nodeDefinition,
  seedForNode,
  audioPortNames,
  audioPortChannels,
} from "./nodes/registry";
import type { StudioProject } from "@/types/studio";

export interface BuildResult {
  program: Program;
  /** The instantiated nodes, so the host can read meters and send events. */
  nodes: Map<string, EngineNode>;
  /** Node types named by the document that this build does not know. */
  unknownTypes: string[];
}

export interface BuildOptions {
  sampleRate: number;
  blockSize: number;
}

/**
 * Turns a document's graph into a runnable program.
 *
 * Only realtime nodes are built. Job-realm nodes describe offline AI pipelines
 * and are executed by the workflow engine on the server, so including them here
 * would be a category error rather than merely useless.
 *
 * Unknown node types are skipped and reported rather than throwing. A document
 * written by a newer version must still open and play what this build
 * understands — refusing the whole song because one node is unrecognised would
 * turn a missing effect into a lost project.
 */
export function buildProgram(
  doc: StudioProject,
  options: BuildOptions,
): BuildResult {
  const nodes = new Map<string, EngineNode>();
  const compileNodes: CompileNode[] = [];
  const unknownTypes: string[] = [];

  for (const documentNode of doc.graph?.nodes ?? []) {
    if (documentNode.realm === "job") continue;

    const definition = nodeDefinition(documentNode.type);
    if (!definition) {
      if (!unknownTypes.includes(documentNode.type)) {
        unknownTypes.push(documentNode.type);
      }
      continue;
    }

    const instance = definition.create({
      sampleRate: options.sampleRate,
      // Derived from the id, so adding a node does not change the noise every
      // other node produces.
      seed: seedForNode(documentNode.id),
      params: (documentNode.params ?? {}) as Record<string, unknown>,
      state: documentNode.state,
    });

    nodes.set(documentNode.id, instance);
    compileNodes.push({
      id: documentNode.id,
      node: instance,
      // Audio ports only. The compiler routes sample buffers; control and
      // event ports are declared for the canvas to validate against and are
      // delivered by the sequencer and the modulation path instead. Filtering
      // here keeps `io.inputs[i]` aligned with the audio ports a node reads.
      inputs: audioPortNames(definition.manifest.inputs),
      outputs: audioPortNames(definition.manifest.outputs),
      outputChannels: audioPortChannels(definition.manifest.outputs),
      breaksCycle: definition.manifest.breaksCycle,
    });
  }

  // Edges to or from a node that was skipped are dropped with it, so an
  // unknown node breaks its own chain rather than failing the compile.
  const edges: CompileEdge[] = [];
  for (const edge of doc.graph?.edges ?? []) {
    if (!nodes.has(edge.from.node) || !nodes.has(edge.to.node)) continue;
    edges.push({
      from: { node: edge.from.node, port: edge.from.port },
      to: { node: edge.to.node, port: edge.to.port },
    });
  }

  const graph: CompileGraph = {
    nodes: orderForOutput(compileNodes, edges),
    edges,
    blockSize: options.blockSize,
  };

  return { program: compile(graph), nodes, unknownTypes };
}

/**
 * Puts the master last in the declaration order.
 *
 * The engine treats the final step's output as the program's result, and the
 * compiler breaks ordering ties by declaration order. Without this, a document
 * that happens to list the master first would render silence — the graph would
 * be correct and the output would not.
 */
function orderForOutput(
  nodes: CompileNode[],
  edges: CompileEdge[],
): CompileNode[] {
  const feedsSomething = new Set(edges.map((edge) => edge.from.node));
  const terminal = nodes.filter((node) => !feedsSomething.has(node.id));
  const rest = nodes.filter((node) => feedsSomething.has(node.id));
  return [...rest, ...terminal];
}

export { CompileError };
