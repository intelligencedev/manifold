import type { StudioProject } from "@/types/studio";

/**
 * Making up identifiers that do not collide.
 *
 * Node and edge ids have to be unique within a document that several clients
 * and agents are editing at once, so a counter is not enough: two clients
 * pasting at the same moment would both pick `gain-3`, and the second op batch
 * to arrive would be rejected — or worse, accepted, leaving two nodes sharing an
 * id and a graph the compiler resolves arbitrarily.
 *
 * The type prefix is for humans. `gen.oscillator` becoming `oscillator-k3f9a2`
 * makes a document diff, an op log and an error message readable, which matters
 * far more here than the handful of bytes it costs.
 */

/** Random suffix. Not `crypto.randomUUID` — an id appears in every error message. */
function suffix(): string {
  return Math.random().toString(36).slice(2, 8);
}

/** A readable stem from a node type: `gen.oscillator` → `oscillator`. */
export function stemOf(type: string): string {
  const last = type.split(".").pop() ?? type;
  return last.replace(/[^a-z0-9]+/gi, "").toLowerCase() || "node";
}

/**
 * A node id that is free in this document.
 *
 * Checked against the document rather than assumed unique, because the whole
 * point is to survive concurrent edits — and because a paste of twenty nodes
 * generates twenty ids in a loop, where `taken` accumulates the ones not yet
 * applied.
 */
export function newNodeId(
  doc: StudioProject,
  type: string,
  taken: Set<string> = new Set(),
): string {
  const stem = stemOf(type);
  const used = new Set([
    ...(doc.graph?.nodes ?? []).map((node) => node.id),
    ...taken,
  ]);

  for (let attempt = 0; attempt < 100; attempt++) {
    const id = `${stem}-${suffix()}`;
    if (!used.has(id)) return id;
  }
  // 100 collisions on a 36^6 space means the random source is broken, not that
  // we were unlucky. Failing loudly beats returning a duplicate.
  throw new Error("could not generate a unique node id");
}

export function newEdgeId(
  doc: StudioProject,
  taken: Set<string> = new Set(),
): string {
  const used = new Set([
    ...(doc.graph?.edges ?? []).map((edge) => edge.id),
    ...taken,
  ]);
  for (let attempt = 0; attempt < 100; attempt++) {
    const id = `e-${suffix()}`;
    if (!used.has(id)) return id;
  }
  throw new Error("could not generate a unique edge id");
}
