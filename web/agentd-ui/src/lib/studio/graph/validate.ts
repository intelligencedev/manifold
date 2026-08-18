import { nodeDefinition } from "@/lib/studio/engine/nodes";
import type { StudioProject } from "@/types/studio";

import { assignable } from "./assignable";
import { findNode, resolvePort } from "./portTypes";

/**
 * Whole-graph diagnostics.
 *
 * Two audiences, one function. The canvas asks "may I make this connection"
 * before an edge exists — that is `canConnect`. The diagnostics strip asks
 * "what is wrong with this document" about edges that already exist, including
 * ones another client or an agent added. Both have to agree, so both go through
 * the same assignability rules.
 *
 * Severity is the load-bearing distinction. An **error** is something the engine
 * cannot do, and it names an edge or node the user can delete. A **warning** is
 * something legal that will probably surprise them. A document from a newer
 * build containing a node type this one lacks is a warning, not an error: the
 * song still plays, and refusing to open it would turn a missing effect into
 * lost work.
 */

export type DiagnosticSeverity = "error" | "warning";

export interface Diagnostic {
  severity: DiagnosticSeverity;
  /** A complete sentence for a person, not a code. */
  message: string;
  /** What to select when the user clicks the diagnostic. */
  nodeId?: string;
  edgeId?: string;
}

export interface ConnectionCheck {
  ok: boolean;
  reason?: string;
  warning?: string;
}

/**
 * May this connection be made?
 *
 * Called while a wire is being dragged, so it must be cheap and it must never
 * throw: a validator that throws mid-drag leaves the canvas in a state the user
 * cannot get out of without a reload.
 */
export function canConnect(
  doc: StudioProject,
  from: { node: string; port: string },
  to: { node: string; port: string },
): ConnectionCheck {
  if (from.node === to.node) {
    return { ok: false, reason: "a node cannot connect to itself" };
  }

  const source = resolvePort(findNode(doc, from.node), from.port, "output");
  const target = resolvePort(findNode(doc, to.node), to.port, "input");

  const verdict = assignable(source, target);
  if (!verdict.ok) return { ok: false, reason: verdict.reason };

  if (hasEdge(doc, from, to)) {
    return { ok: false, reason: "these ports are already connected" };
  }

  // A cycle is checked last, because it is the most expensive test and the
  // least common failure — and because reporting it before a type error would
  // be a confusing answer to a wire that was never going to be legal anyway.
  if (createsCycle(doc, from.node, to.node)) {
    return {
      ok: false,
      reason:
        "that would make a loop — insert a Feedback node to close it deliberately",
    };
  }

  return { ok: true, warning: verdict.warning };
}

function hasEdge(
  doc: StudioProject,
  from: { node: string; port: string },
  to: { node: string; port: string },
): boolean {
  return (doc.graph?.edges ?? []).some(
    (edge) =>
      edge.from.node === from.node &&
      edge.from.port === from.port &&
      edge.to.node === to.node &&
      edge.to.port === to.port,
  );
}

/**
 * Would adding `from → to` close a loop?
 *
 * Walks forward from `to` looking for `from`. Nodes that deliberately read the
 * previous block do not propagate the search, because that is exactly what they
 * are for: `util.feedback` makes a cycle renderable by introducing a block of
 * delay, so a path through one is not a cycle the compiler cannot order.
 */
export function createsCycle(
  doc: StudioProject,
  from: string,
  to: string,
): boolean {
  if (from === to) return true;

  const outgoing = new Map<string, string[]>();
  for (const edge of doc.graph?.edges ?? []) {
    const list = outgoing.get(edge.from.node);
    if (list) list.push(edge.to.node);
    else outgoing.set(edge.from.node, [edge.to.node]);
  }

  const seen = new Set<string>();
  const stack = [to];
  while (stack.length > 0) {
    const current = stack.pop()!;
    if (current === from) return true;
    if (seen.has(current)) continue;
    seen.add(current);

    if (breaksCycle(doc, current)) continue;
    for (const next of outgoing.get(current) ?? []) stack.push(next);
  }
  return false;
}

function breaksCycle(doc: StudioProject, nodeId: string): boolean {
  const node = findNode(doc, nodeId);
  if (!node) return false;
  return nodeDefinition(node.type)?.manifest.breaksCycle === true;
}

/**
 * Everything wrong with the graph as it stands.
 *
 * Ordered errors first, then warnings, each in document order, so the strip
 * reads the same way twice for the same document — a diagnostics list that
 * reshuffles itself is one people stop reading.
 */
export function validateGraph(doc: StudioProject): Diagnostic[] {
  const errors: Diagnostic[] = [];
  const warnings: Diagnostic[] = [];

  const nodes = doc.graph?.nodes ?? [];
  const edges = doc.graph?.edges ?? [];

  const ids = new Set<string>();
  for (const node of nodes) {
    if (ids.has(node.id)) {
      errors.push({
        severity: "error",
        message: `two nodes share the id "${node.id}"`,
        nodeId: node.id,
      });
    }
    ids.add(node.id);

    const definition = nodeDefinition(node.type);
    if (node.realm === "rt" && !definition) {
      warnings.push({
        severity: "warning",
        message: `"${node.type}" is not available in this build and will be silent`,
        nodeId: node.id,
      });
      continue;
    }

    // Parameters the node type does not declare are dead data: the node never
    // reads them, so a control writing one appears to work and changes nothing.
    // Worth a warning because the failure is silent — writing `gain` where the
    // manifest says `gain_db` costs an afternoon otherwise.
    if (definition) {
      const declared = new Set([
        ...definition.manifest.params.map((param) => param.name),
        ...(definition.manifest.options ?? []).map((option) => option.name),
      ]);
      for (const name of Object.keys(node.params ?? {})) {
        if (declared.has(name)) continue;
        warnings.push({
          severity: "warning",
          message: `"${node.title || node.type}" has no parameter called "${name}" — it is ignored`,
          nodeId: node.id,
        });
      }
    }
  }

  for (const edge of edges) {
    const source = resolvePort(
      findNode(doc, edge.from.node),
      edge.from.port,
      "output",
    );
    const target = resolvePort(
      findNode(doc, edge.to.node),
      edge.to.port,
      "input",
    );

    // An edge on a node this build cannot construct is already reported as a
    // node warning; repeating it per edge would bury the real errors.
    if (
      (!source.found && isUnknownType(doc, edge.from.node)) ||
      (!target.found && isUnknownType(doc, edge.to.node))
    ) {
      continue;
    }

    const verdict = assignable(source, target);
    if (!verdict.ok) {
      errors.push({
        severity: "error",
        message: verdict.reason ?? "this connection is not valid",
        edgeId: edge.id,
      });
    } else if (verdict.warning) {
      warnings.push({
        severity: "warning",
        message: verdict.warning,
        edgeId: edge.id,
      });
    }
  }

  // A cycle is a property of the graph rather than of any one edge, so it is
  // found once here rather than re-derived per edge.
  const loop = findCycle(doc);
  if (loop) {
    errors.push({
      severity: "error",
      message: `these nodes form a loop: ${loop.join(" → ")} — insert a Feedback node to close it`,
      nodeId: loop[0],
    });
  }

  return [...errors, ...warnings];
}

function isUnknownType(doc: StudioProject, nodeId: string): boolean {
  const node = findNode(doc, nodeId);
  if (!node) return false;
  return node.realm === "job" || !nodeDefinition(node.type);
}

/**
 * One cycle in the graph, as a node path, or null.
 *
 * Returns the path rather than a boolean so the message can name the nodes
 * involved. "Your graph has a cycle" in a patch of forty nodes is not an
 * actionable statement.
 */
export function findCycle(doc: StudioProject): string[] | null {
  const outgoing = new Map<string, string[]>();
  for (const edge of doc.graph?.edges ?? []) {
    const list = outgoing.get(edge.from.node);
    if (list) list.push(edge.to.node);
    else outgoing.set(edge.from.node, [edge.to.node]);
  }

  const WHITE = 0;
  const GREY = 1;
  const BLACK = 2;
  const colour = new Map<string, number>();
  const path: string[] = [];

  const visit = (id: string): string[] | null => {
    if (breaksCycle(doc, id)) return null;
    colour.set(id, GREY);
    path.push(id);

    for (const next of outgoing.get(id) ?? []) {
      const state = colour.get(next) ?? WHITE;
      if (state === GREY) {
        // Trim to the cycle itself: the walk that reached it is not part of it.
        return [...path.slice(path.indexOf(next)), next];
      }
      if (state === WHITE) {
        const found = visit(next);
        if (found) return found;
      }
    }

    path.pop();
    colour.set(id, BLACK);
    return null;
  };

  for (const node of doc.graph?.nodes ?? []) {
    if ((colour.get(node.id) ?? WHITE) === WHITE) {
      const found = visit(node.id);
      if (found) return found;
    }
  }
  return null;
}
