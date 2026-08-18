import { kernel } from "../kernel";
import { AudioBus } from "./bus";
import type { EngineNode } from "./node";

/**
 * Compiling a graph into a render schedule.
 *
 * The compiler does the work that must not happen per block: ordering nodes so
 * every input is ready before it is read, allocating every buffer, deciding
 * where fan-in sums, breaking cycles, and computing delay compensation. What is
 * left at render time is a flat list of steps.
 */

export interface CompileNode {
  id: string;
  node: EngineNode;
  /** Audio input ports, in order. */
  inputs: string[];
  /** Audio output ports, in order. */
  outputs: string[];
  /** Channel count for each output port. */
  outputChannels: number[];
  /** Event port names, which carry queued messages rather than buffers. */
  eventInputs?: string[];
  eventOutputs?: string[];
  /**
   * True for a node that deliberately reads the previous block, breaking a
   * cycle. `util.feedback` is the only such node, and it exists so feedback
   * patches are possible without making the whole graph unorderable.
   */
  breaksCycle?: boolean;
}

export interface CompileEdge {
  from: { node: string; port: string };
  to: { node: string; port: string };
  /** Modulation depth, for an edge whose target is a `param:` port. */
  amount?: number;
}

/**
 * A `param:<name>` target names a parameter rather than a port.
 *
 * Modulation edges take part in ordering — the source has to render before the
 * node reading it — but not in input wiring, and not in latency: delaying a
 * node's audio because its cutoff is modulated would compensate for a path that
 * carries no sound.
 */
export const PARAM_PREFIX = "param:";

export function modulatedParam(port: string): string | null {
  return port.startsWith(PARAM_PREFIX) ? port.slice(PARAM_PREFIX.length) : null;
}

/**
 * One node forwarding its events to another.
 *
 * Events do not travel in buffers — they are queued per node by the sequencer
 * and the live router — so an edge between two event ports means "copy what
 * arrived here to there" rather than "read that buffer". Resolved at compile
 * time and applied in topological order, so a chain of MIDI effects passes
 * notes along in one block rather than one node per block.
 */
export interface EventLink {
  from: string;
  to: string;
}

/** One modulation source feeding one parameter. */
export interface ModulationStep {
  param: string;
  /** Buffer index of the source's output. */
  source: number;
  amount: number;
}

export interface CompileGraph {
  nodes: CompileNode[];
  edges: CompileEdge[];
  blockSize: number;
}

/** One node's place in the render order, with its buffers resolved. */
export interface ProgramStep {
  id: string;
  node: EngineNode;
  /** Buffer index per input port; -1 means "no connection, render silence". */
  inputBuffers: number[];
  outputBuffers: number[];
  /** Compensation delay applied to each input, in samples. */
  inputDelays: number[];
  /**
   * Fan-in summing feeding this node's inputs, performed immediately before it
   * runs.
   *
   * It belongs to the step rather than to the program as a whole because the
   * sources are only valid once their producers have run, and producers run
   * earlier in the same topological order. Summing everything up front would
   * read buffers that this block has not written yet.
   */
  summing: SummingStep[];
  /** Nodes whose events this one also receives. */
  eventSources: string[];
  /**
   * Control sources feeding this node's parameters.
   *
   * Applied immediately before the node runs, for the same reason as `summing`:
   * the source has been written by an earlier step in this block, and reading
   * it up front would read last block's value.
   */
  modulation: ModulationStep[];
}

/** Fan-in summing: several sources added into one scratch buffer. */
export interface SummingStep {
  target: number;
  sources: number[];
}

export interface Program {
  steps: ProgramStep[];
  buffers: AudioBus[];
  /**
   * Every summing step, in program order. Held for inspection and tests; the
   * render loop uses the copies attached to each step. The source order is
   * fixed at compile time because floating-point addition is not associative:
   * summing the same signals in a different order is a different rendering, and
   * goldens would not reproduce.
   */
  summing: SummingStep[];
  blockSize: number;
  /** Total latency from the graph's inputs to its output, in samples. */
  latency: number;
  diagnostics: Diagnostic[];
}

export interface Diagnostic {
  severity: "error" | "warning";
  nodeId?: string;
  message: string;
}

export class CompileError extends Error {
  readonly diagnostics: Diagnostic[];
  constructor(diagnostics: Diagnostic[]) {
    super(diagnostics.map((d) => d.message).join("; "));
    this.name = "CompileError";
    this.diagnostics = diagnostics;
  }
}

/**
 * Orders nodes so that every node runs after the nodes feeding it.
 *
 * Kahn's algorithm over the edges, with edges into cycle-breaking nodes ignored
 * for ordering purposes: a `util.feedback` node reads last block's buffer, so it
 * does not actually depend on its producer within this block. Without that, any
 * feedback patch would be unorderable and the graph would be rejected.
 *
 * Ties are broken by the node's position in the input array rather than by set
 * iteration order, so the same graph always compiles to the same order — which
 * matters because floating-point summation is not associative and a different
 * order is a different rendering.
 */
function topologicalOrder(graph: CompileGraph): {
  order: CompileNode[];
  diagnostics: Diagnostic[];
} {
  const diagnostics: Diagnostic[] = [];
  const byId = new Map(graph.nodes.map((node) => [node.id, node]));
  const index = new Map(graph.nodes.map((node, i) => [node.id, i]));

  const dependencies = new Map<string, Set<string>>();
  const dependents = new Map<string, Set<string>>();
  for (const node of graph.nodes) {
    dependencies.set(node.id, new Set());
    dependents.set(node.id, new Set());
  }

  for (const edge of graph.edges) {
    const target = byId.get(edge.to.node);
    if (!byId.has(edge.from.node) || !target) {
      diagnostics.push({
        severity: "error",
        message: `edge references a node that is not in the graph: ${edge.from.node} -> ${edge.to.node}`,
      });
      continue;
    }
    // A cycle-breaking node reads the previous block, so it imposes no
    // within-block ordering constraint.
    if (target.breaksCycle) continue;
    dependencies.get(edge.to.node)?.add(edge.from.node);
    dependents.get(edge.from.node)?.add(edge.to.node);
  }

  const ready = graph.nodes
    .filter((node) => (dependencies.get(node.id)?.size ?? 0) === 0)
    .sort((a, b) => (index.get(a.id) ?? 0) - (index.get(b.id) ?? 0));

  const order: CompileNode[] = [];
  while (ready.length > 0) {
    const node = ready.shift() as CompileNode;
    order.push(node);

    const next: CompileNode[] = [];
    for (const dependentId of dependents.get(node.id) ?? []) {
      const remaining = dependencies.get(dependentId);
      remaining?.delete(node.id);
      if (remaining && remaining.size === 0) {
        const dependent = byId.get(dependentId);
        if (dependent) next.push(dependent);
      }
    }
    next.sort((a, b) => (index.get(a.id) ?? 0) - (index.get(b.id) ?? 0));
    ready.push(...next);
    ready.sort((a, b) => (index.get(a.id) ?? 0) - (index.get(b.id) ?? 0));
  }

  if (order.length !== graph.nodes.length) {
    const stuck = graph.nodes
      .filter((node) => !order.includes(node))
      .map((node) => node.id);
    diagnostics.push({
      severity: "error",
      message:
        `the graph contains a cycle through ${stuck.join(", ")}. ` +
        `Insert a util.feedback node to break it: feedback is only possible ` +
        `with an explicit one-block delay.`,
    });
  }

  return { order, diagnostics };
}

/**
 * Computes each node's latency and the compensating delay for each input.
 *
 * A node fed by two paths of unequal latency hears them misaligned — the
 * classic symptom being a parallel compressor that phases against the dry
 * signal. Each input is delayed to match the longest path reaching that node,
 * so everything arrives together.
 */
function computeLatency(
  order: CompileNode[],
  incoming: Map<string, CompileEdge[]>,
): { nodeLatency: Map<string, number>; total: number } {
  const nodeLatency = new Map<string, number>();
  let total = 0;

  for (const node of order) {
    const edges = incoming.get(node.id) ?? [];
    let upstream = 0;
    for (const edge of edges) {
      upstream = Math.max(upstream, nodeLatency.get(edge.from.node) ?? 0);
    }
    const own = node.node.latency?.() ?? 0;
    const latency = upstream + own;
    nodeLatency.set(node.id, latency);
    total = Math.max(total, latency);
  }

  return { nodeLatency, total };
}

/**
 * Compiles a graph into a program.
 *
 * Every buffer is allocated here. The render loop reads from this structure and
 * allocates nothing, because allocation in the audio callback risks a
 * collection pause, and a pause is a dropout.
 */
export function compile(graph: CompileGraph): Program {
  const { order, diagnostics } = topologicalOrder(graph);
  const errors = diagnostics.filter((d) => d.severity === "error");
  if (errors.length > 0) throw new CompileError(diagnostics);

  const incoming = new Map<string, CompileEdge[]>();
  for (const node of graph.nodes) incoming.set(node.id, []);
  for (const edge of graph.edges) incoming.get(edge.to.node)?.push(edge);

  // Latency ignores modulation: a control edge carries no sound, so delaying
  // the audio path to align with it would compensate for nothing.
  const audioIncoming = new Map<string, CompileEdge[]>();
  for (const [id, edges] of incoming) {
    audioIncoming.set(
      id,
      edges.filter((edge) => modulatedParam(edge.to.port) === null),
    );
  }
  const { nodeLatency, total } = computeLatency(order, audioIncoming);

  const buffers: AudioBus[] = [];
  /** Buffer index for each (node, output port). */
  const outputBuffer = new Map<string, number>();

  // Claim a fresh arena generation before allocating anything. The program
  // currently playing keeps the other one until the compile after this.
  kernel().beginProgram();

  const allocate = (channels: number): number => {
    // Arena-backed: these live for the whole program and are what the fan-in
    // summing loop runs on, which is the loop the SIMD kernel exists for.
    buffers.push(new AudioBus(channels, graph.blockSize, true));
    return buffers.length - 1;
  };

  // Each output port gets its own buffer. Reusing buffers across nodes would
  // save memory, but a node reading its own output port (a feedback path) makes
  // the aliasing rules subtle, and getting them wrong is silent corruption
  // rather than a crash. Buffers are cheap; correctness here is not.
  for (const node of order) {
    node.outputs.forEach((port, i) => {
      const channels = node.outputChannels[i] ?? 2;
      outputBuffer.set(`${node.id}:${port}`, allocate(channels));
    });
  }

  const summing: SummingStep[] = [];

  // Which ports carry events, so an edge between two of them is routed as an
  // event link rather than looked up as a buffer that was never allocated.
  const eventPorts = new Set<string>();
  for (const node of order) {
    for (const port of node.eventInputs ?? []) {
      eventPorts.add(`${node.id}:in:${port}`);
    }
    for (const port of node.eventOutputs ?? []) {
      eventPorts.add(`${node.id}:out:${port}`);
    }
  }

  const steps: ProgramStep[] = order.map((node) => {
    const edges = incoming.get(node.id) ?? [];
    const stepSumming: SummingStep[] = [];

    const inputBuffers = node.inputs.map((port) => {
      const feeding = edges.filter((edge) => edge.to.port === port);
      if (feeding.length === 0) return -1;
      if (feeding.length === 1) {
        return (
          outputBuffer.get(`${feeding[0].from.node}:${feeding[0].from.port}`) ??
          -1
        );
      }
      // Fan-in: several sources into one port sum into a scratch buffer.
      const scratch = allocate(2);
      const plan: SummingStep = {
        target: scratch,
        sources: feeding.map(
          (edge) =>
            outputBuffer.get(`${edge.from.node}:${edge.from.port}`) ?? -1,
        ),
      };
      summing.push(plan);
      // Also attached to the step, so the render loop can sum immediately
      // before this node runs rather than up front, when the sources have not
      // been written yet.
      stepSumming.push(plan);
      return scratch;
    });

    // Modulation sources are resolved here rather than at render time: the
    // buffer index cannot change once the program is compiled, and looking it
    // up per block would put a map lookup in the audio callback.
    const eventSources: string[] = [];
    for (const edge of edges) {
      if (!eventPorts.has(`${edge.to.node}:in:${edge.to.port}`)) continue;
      eventSources.push(edge.from.node);
    }

    const modulation: ModulationStep[] = [];
    for (const edge of edges) {
      const param = modulatedParam(edge.to.port);
      if (param === null) continue;
      const source = outputBuffer.get(`${edge.from.node}:${edge.from.port}`);
      if (source === undefined) continue;
      modulation.push({ param, source, amount: edge.amount ?? 1 });
    }

    const inputDelays = node.inputs.map((port) => {
      const feeding = edges.filter((edge) => edge.to.port === port);
      if (feeding.length === 0) return 0;
      const longest = Math.max(
        ...feeding.map((edge) => nodeLatency.get(edge.from.node) ?? 0),
      );
      const arriving = Math.min(
        ...feeding.map((edge) => nodeLatency.get(edge.from.node) ?? 0),
      );
      return longest - arriving;
    });

    return {
      id: node.id,
      node: node.node,
      inputBuffers,
      outputBuffers: node.outputs.map(
        (port) => outputBuffer.get(`${node.id}:${port}`) ?? -1,
      ),
      inputDelays,
      summing: stepSumming,
      eventSources,
      modulation,
    };
  });

  return {
    steps,
    buffers,
    summing,
    blockSize: graph.blockSize,
    latency: total,
    diagnostics: diagnostics.filter((d) => d.severity === "warning"),
  };
}
