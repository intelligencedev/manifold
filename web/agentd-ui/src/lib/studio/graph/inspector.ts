import type { OptionSpec, ParamSpec } from "@/lib/studio/engine/core/node";
import { nodeDefinition } from "@/lib/studio/engine/nodes";
import type { StudioGraphEdge, StudioProject } from "@/types/studio";

import { paramName } from "./portTypes";

/**
 * What the inspector shows, worked out from the manifest.
 *
 * Pure, so the arithmetic that decides where a knob sits and what a drag means
 * is testable without mounting anything. The component below it only turns this
 * into elements and pointer events.
 */

export interface ParamRow {
  spec: ParamSpec;
  /** Current value, falling back to the manifest default. */
  value: number;
  /** Whether the document actually carries a value, or this is the default. */
  explicit: boolean;
  /** Control edges targeting this parameter. */
  modulation: StudioGraphEdge[];
}

export interface OptionRow {
  spec: OptionSpec;
  value: string;
}

export interface Inspection {
  nodeId: string;
  type: string;
  title: string;
  category: string;
  bypass: boolean;
  /** True when this build cannot construct the type; nothing is editable. */
  unknown: boolean;
  params: ParamRow[];
  options: OptionRow[];
}

/**
 * Describes one node for the inspector.
 *
 * Returns null for a node the document does not have. A node this build cannot
 * construct returns an `unknown` inspection rather than null: the user still
 * needs to see what is selected, and to be told why there is nothing to edit,
 * rather than facing an empty panel that looks broken.
 */
export function inspect(doc: StudioProject, nodeId: string): Inspection | null {
  const node = (doc.graph?.nodes ?? []).find((n) => n.id === nodeId);
  if (!node) return null;

  const definition = nodeDefinition(node.type);
  const params = node.params ?? {};

  if (!definition) {
    return {
      nodeId,
      type: node.type,
      title: node.title || node.type,
      category: node.realm === "job" ? "job" : "unknown",
      bypass: node.bypass === true,
      unknown: true,
      params: [],
      options: [],
    };
  }

  const modulationByParam = incomingModulation(doc, nodeId);

  return {
    nodeId,
    type: node.type,
    title: node.title || definition.manifest.title,
    category: definition.manifest.category,
    bypass: node.bypass === true,
    unknown: false,
    params: definition.manifest.params.map((spec) => {
      const raw = params[spec.name];
      const explicit = typeof raw === "number" && Number.isFinite(raw);
      return {
        spec,
        value: explicit ? raw : spec.default,
        explicit,
        modulation: modulationByParam.get(spec.name) ?? [],
      };
    }),
    options: (definition.manifest.options ?? []).map((spec) => {
      const raw = params[spec.name];
      const known = spec.choices.some((choice) => choice.value === raw);
      return { spec, value: known ? (raw as string) : spec.default };
    }),
  };
}

/** Control edges landing on each of a node's parameters. */
export function incomingModulation(
  doc: StudioProject,
  nodeId: string,
): Map<string, StudioGraphEdge[]> {
  const byParam = new Map<string, StudioGraphEdge[]>();
  for (const edge of doc.graph?.edges ?? []) {
    if (edge.to.node !== nodeId) continue;
    const param = paramName(edge.to.port);
    if (param === null) continue;
    const list = byParam.get(param);
    if (list) list.push(edge);
    else byParam.set(param, [edge]);
  }
  return byParam;
}

/**
 * Position of a value on its control, 0..1.
 *
 * Exponential parameters are laid out logarithmically, because a frequency
 * control that is linear spends nine tenths of its travel above 2 kHz and makes
 * the octave a musician actually wants unusable.
 */
export function normalize(spec: ParamSpec, value: number): number {
  const clamped = Math.max(spec.min, Math.min(spec.max, value));
  if (spec.curve === "exponential") {
    // Guarded, because log(0) is -Infinity and a minimum of zero is common —
    // `frequency` starts at 0. The floor keeps the low end usable rather than
    // collapsing it to a single pixel.
    const floor = spec.min > 0 ? spec.min : Math.max(spec.max * 1e-4, 1e-6);
    if (clamped <= floor) return 0;
    return Math.log(clamped / floor) / Math.log(spec.max / floor);
  }
  const span = spec.max - spec.min;
  return span > 0 ? (clamped - spec.min) / span : 0;
}

/** The inverse of {@link normalize}. */
export function denormalize(spec: ParamSpec, position: number): number {
  const clamped = Math.max(0, Math.min(1, position));
  if (spec.curve === "exponential") {
    const floor = spec.min > 0 ? spec.min : Math.max(spec.max * 1e-4, 1e-6);
    const value = floor * Math.pow(spec.max / floor, clamped);
    return Math.max(spec.min, Math.min(spec.max, value));
  }
  return spec.min + clamped * (spec.max - spec.min);
}

/**
 * The value after dragging.
 *
 * `fine` is held-shift: the same gesture covers a twentieth of the range, which
 * is what makes a 0–20000 Hz control usable for setting 440 rather than a
 * choice between 380 and 500.
 */
export function dragTo(
  spec: ParamSpec,
  value: number,
  deltaPixels: number,
  options: { fine?: boolean; pixelsForFullRange?: number } = {},
): number {
  const travel = options.pixelsForFullRange ?? 200;
  const scale = options.fine ? 0.05 : 1;
  const next = normalize(spec, value) + (deltaPixels / travel) * scale;
  return denormalize(spec, next);
}

/**
 * How a value is written next to its control.
 *
 * Units are inferred from the parameter's name rather than declared, which is a
 * deliberate trade: adding a `unit` field to every spec is more code and more to
 * keep in step than a lookup that is wrong only for a parameter nobody has
 * written yet. Revisit if a node arrives whose name collides misleadingly.
 */
export function formatValue(spec: ParamSpec, value: number): string {
  const name = spec.name.toLowerCase();
  if (name.endsWith("_db") || name.endsWith("db")) {
    return `${value.toFixed(1)} dB`;
  }
  if (name.includes("freq") || name.includes("cutoff")) {
    return value >= 1000
      ? `${(value / 1000).toFixed(2)} kHz`
      : `${value.toFixed(1)} Hz`;
  }
  if (name.includes("ms") || name.includes("time")) {
    return `${value.toFixed(1)} ms`;
  }
  if (name === "pan") {
    if (Math.abs(value) < 0.005) return "C";
    return value < 0
      ? `L${Math.round(-value * 100)}`
      : `R${Math.round(value * 100)}`;
  }
  // A plain ratio. Three decimals is enough to see a fader move and few enough
  // that the number does not jitter distractingly while dragging.
  return value.toFixed(3);
}
