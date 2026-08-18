import {
  CompileError,
  compile,
  type CompileEdge,
  type CompileGraph,
  type CompileNode,
  type Program,
} from "./core/compile";
import type { EngineNode } from "./core/node";
import {
  nodeDefinition,
  seedForNode,
  signalPortNames,
  signalPortChannels,
} from "./nodes";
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
      // Audio and control ports both get buffers; event ports do not, because
      // events travel through the queue. Filtering here keeps `io.inputs[i]`
      // aligned with the ports a node actually reads.
      inputs: signalPortNames(definition.manifest.inputs),
      outputs: signalPortNames(definition.manifest.outputs),
      outputChannels: signalPortChannels(definition.manifest.outputs),
      breaksCycle: definition.manifest.breaksCycle,
    });
  }

  // Edges to or from a node that was skipped are dropped with it, so an
  // unknown node breaks its own chain rather than failing the compile.
  // Which nodes are the mix output. Collected from the document rather than
  // guessed from the graph's shape, because "the node nothing reads" is true of
  // every unconnected node, not just the master.
  const masterIds = new Set(
    (doc.graph?.nodes ?? [])
      .filter((node) => node.type === "mix.master" && nodes.has(node.id))
      .map((node) => node.id),
  );

  const edges: CompileEdge[] = [];
  for (const edge of doc.graph?.edges ?? []) {
    if (!nodes.has(edge.from.node) || !nodes.has(edge.to.node)) continue;
    edges.push({
      from: { node: edge.from.node, port: edge.from.port },
      to: { node: edge.to.node, port: edge.to.port },
      // Carried through, or every modulation edge compiles at full depth: the
      // amount slider would move and change nothing, and a zero amount would
      // modulate exactly as hard as a full one.
      amount: edge.amount,
    });
  }

  const graph: CompileGraph = {
    nodes: orderForOutput(compileNodes, edges, masterIds),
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
 *
 * Terminals go last, and **the master goes after them**. Sorting only by
 * terminal-ness was not enough: any node that feeds nothing is a terminal, so a
 * document listing an unconnected LFO after the master made the LFO the final
 * step, and the program output became a control signal instead of the mix. That
 * is silence or noise depending on the modulator, from a graph that is entirely
 * valid and looks right on the canvas.
 */
function orderForOutput(
  nodes: CompileNode[],
  edges: CompileEdge[],
  masterIds: ReadonlySet<string>,
): CompileNode[] {
  const feedsSomething = new Set(edges.map((edge) => edge.from.node));
  const rest: CompileNode[] = [];
  const terminal: CompileNode[] = [];
  const master: CompileNode[] = [];

  for (const node of nodes) {
    if (masterIds.has(node.id)) master.push(node);
    else if (feedsSomething.has(node.id)) rest.push(node);
    else terminal.push(node);
  }

  return [...rest, ...terminal, ...master];
}

export { CompileError };
