import {
  findPort,
  nodeDefinition,
  type PortKind,
  type PortSpec,
} from "@/lib/studio/engine/nodes";
import type { StudioGraphNode, StudioProject } from "@/types/studio";

/**
 * Resolving a port reference to what it actually is.
 *
 * An edge names a node and a port as strings. Everything downstream — colouring
 * a handle, refusing a wire, adapting channels — needs to know what that string
 * refers to, and there are four possibilities, only two of which are a port in
 * the manifest sense:
 *
 *   - a declared port on an rt node,
 *   - a `param:<name>` target, which is a parameter accepting modulation,
 *   - a port on a job-realm node, typed by the WARPP vocabulary,
 *   - nothing at all, because the node type is unknown to this build.
 *
 * Keeping that resolution in one place is what stops the canvas, the validator
 * and the inspector each inventing their own slightly different answer.
 */

/** The `param:` prefix marks an edge targeting a parameter rather than a port. */
export const PARAM_PORT_PREFIX = "param:";

export function paramPort(name: string): string {
  return `${PARAM_PORT_PREFIX}${name}`;
}

/** The parameter a `param:<name>` port refers to, or null. */
export function paramName(port: string): string | null {
  return port.startsWith(PARAM_PORT_PREFIX)
    ? port.slice(PARAM_PORT_PREFIX.length)
    : null;
}

export type ResolvedPort =
  | {
      found: true;
      kind: PortKind;
      /** Audio only. */
      channels: number;
      spec: PortSpec;
      isParam: false;
    }
  | {
      found: true;
      kind: "control";
      channels: 0;
      spec: null;
      isParam: true;
      /** The parameter being modulated. */
      param: string;
      min: number;
      max: number;
    }
  | { found: false; reason: string };

export type PortSide = "input" | "output";

/**
 * Looks up one end of an edge.
 *
 * `side` matters because a name can legitimately appear on both sides of a
 * node: `util.gain` has an `in` and an `out`, and an edge that got them the
 * wrong way round should be refused rather than silently resolved to whichever
 * the lookup happened to find first.
 */
export function resolvePort(
  node: StudioGraphNode | undefined,
  port: string,
  side: PortSide,
): ResolvedPort {
  if (!node) {
    return { found: false, reason: "that node is not in the graph" };
  }

  const definition = nodeDefinition(node.type);
  if (!definition) {
    // Job-realm nodes are understood but not built here, and a document from a
    // newer build can legitimately contain types this one lacks. Neither is a
    // validation failure worth blocking on — see `validate.ts`.
    return {
      found: false,
      reason:
        node.realm === "job"
          ? `"${node.type}" runs in the workflow engine, not the audio graph`
          : `this build does not know the node type "${node.type}"`,
    };
  }

  const parameter = paramName(port);
  if (parameter !== null) {
    if (side === "output") {
      return {
        found: false,
        reason: "a parameter is a destination, not a source",
      };
    }
    const spec = definition.manifest.params.find((p) => p.name === parameter);
    if (!spec) {
      return {
        found: false,
        reason: `"${node.title || node.type}" has no parameter called "${parameter}"`,
      };
    }
    return {
      found: true,
      kind: "control",
      channels: 0,
      spec: null,
      isParam: true,
      param: parameter,
      min: spec.min,
      max: spec.max,
    };
  }

  const ports =
    side === "input" ? definition.manifest.inputs : definition.manifest.outputs;
  const spec = findPort(ports, port);
  if (!spec) {
    const available = ports.map((p) => p.name);
    return {
      found: false,
      reason: available.length
        ? `"${node.title || node.type}" has no ${side} called "${port}" (it has ${available.join(", ")})`
        : `"${node.title || node.type}" has no ${side}s`,
    };
  }

  return {
    found: true,
    kind: spec.kind,
    channels: spec.kind === "audio" ? (spec.channels ?? 2) : 0,
    spec,
    isParam: false,
  };
}

/** Every port on a node, for the canvas to draw handles from. */
export function portsOf(node: StudioGraphNode, side: PortSide): PortSpec[] {
  const definition = nodeDefinition(node.type);
  if (!definition) return [];
  return side === "input"
    ? definition.manifest.inputs
    : definition.manifest.outputs;
}

export function findNode(
  doc: StudioProject,
  id: string,
): StudioGraphNode | undefined {
  return doc.graph?.nodes?.find((node) => node.id === id);
}

/**
 * The colour a port kind is drawn in.
 *
 * Returned as a theme token rather than a literal, so handles follow light and
 * dark like everything else. Kind rather than data type, because kind is what
 * decides whether a wire is legal — colouring by anything finer would suggest
 * distinctions the validator does not make.
 */
export function portColorToken(kind: PortKind): string {
  switch (kind) {
    case "audio":
      return "--color-live";
    case "control":
      return "--color-accent";
    case "event":
      return "--color-warning";
  }
}
