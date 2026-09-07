import type { MidiMessage } from "./message";
import type {
  StudioMidiMapping,
  StudioMidiTarget,
  StudioProject,
} from "@/types/studio";

/**
 * Binding a hardware control to something it changes.
 *
 * The interaction is: pick a target, wiggle a knob, done. That is two lines of
 * state — what we are listening for, and what the last thing we heard was — and
 * a set of rules about which messages count. Keeping it here rather than in a
 * component means each rule is a test rather than a thing to try by hand with a
 * controller plugged in.
 */

export interface LearnState {
  /** What the next controller message will be bound to, or null when idle. */
  target: StudioMidiTarget | null;
}

export interface LearnResult {
  mapping: StudioMidiMapping;
  /** A mapping this one replaces, if the control was already bound. */
  replaced?: StudioMidiMapping;
}

/**
 * Whether a message can be learned from.
 *
 * Only control changes. A note would be a tempting thing to allow — pads send
 * them — but a note is what the *instrument* wants, and binding one to a
 * parameter would make that pad both play and twist a knob. Pads-as-controls is
 * a separate feature with its own switch.
 *
 * Controllers 120-127 are channel-mode messages: all-notes-off, omni, and the
 * rest. A controller emits them when panicking or when a cable is pulled, so
 * learning one binds a parameter to a message that fires at the worst moment.
 */
export function isLearnable(message: MidiMessage): boolean {
  return message.type === "control_change" && message.controller < 120;
}

/**
 * Builds the mapping a learned message implies.
 *
 * Returns null when the message cannot be learned from, so a stray note during
 * learn mode leaves it armed rather than binding something surprising.
 */
export function learnFrom(
  message: MidiMessage,
  target: StudioMidiTarget,
  existing: readonly StudioMidiMapping[],
  newId: () => string,
): LearnResult | null {
  if (!isLearnable(message) || message.type !== "control_change") return null;

  // One control drives one thing. Rebinding replaces rather than adds, because
  // a knob that moves two parameters at once is almost never what was meant and
  // is very hard to notice — the second binding is silent until that parameter
  // happens to be visible.
  const replaced = existing.find(
    (mapping) =>
      mapping.controller === message.controller &&
      (mapping.channel ?? null) === message.channel,
  );

  return {
    mapping: {
      id: replaced?.id ?? newId(),
      controller: message.controller,
      channel: message.channel,
      target,
    },
    replaced,
  };
}

/** The mappings a document carries. */
export function mappingsOf(doc: StudioProject): StudioMidiMapping[] {
  return doc.settings?.midi_map ?? [];
}

/**
 * Settings with a mapping added or replaced.
 *
 * Returns whole settings rather than a patch because `project.set_settings`
 * replaces wholesale and already has an inverse — reusing it means MIDI
 * mappings undo and sync like everything else without a new operation, a new
 * reducer on both sides, and new conformance fixtures.
 */
export function withMapping(
  doc: StudioProject,
  mapping: StudioMidiMapping,
): StudioProject["settings"] {
  const existing = mappingsOf(doc);
  const at = existing.findIndex((entry) => entry.id === mapping.id);
  const next = [...existing];
  if (at >= 0) next[at] = mapping;
  else next.push(mapping);
  return { ...doc.settings, midi_map: next };
}

export function withoutMapping(
  doc: StudioProject,
  id: string,
): StudioProject["settings"] {
  const next = mappingsOf(doc).filter((mapping) => mapping.id !== id);
  // Dropped entirely when empty, so a document that has never used MIDI does
  // not carry an empty array that shows up in every diff.
  const settings = { ...doc.settings };
  if (next.length > 0) settings.midi_map = next;
  else delete settings.midi_map;
  return settings;
}

export interface ResolvedControl {
  mapping: StudioMidiMapping;
  /** The value to apply, already scaled into the target's range. */
  value: number;
}

/**
 * What an incoming controller message should change.
 *
 * Returns every mapping that matches, because a document can legitimately carry
 * one control bound on channel 1 and another on any channel; `learnFrom` only
 * prevents creating a duplicate through the UI, and a document can arrive from
 * an agent or another client.
 */
export function resolveControl(
  message: MidiMessage,
  mappings: readonly StudioMidiMapping[],
  rangeOf: (target: StudioMidiTarget) => { min: number; max: number } | null,
): ResolvedControl[] {
  if (message.type !== "control_change") return [];

  const matched: ResolvedControl[] = [];
  for (const mapping of mappings) {
    if (mapping.controller !== message.controller) continue;
    if (mapping.channel !== undefined && mapping.channel !== message.channel) {
      continue;
    }

    const range =
      mapping.min !== undefined && mapping.max !== undefined
        ? { min: mapping.min, max: mapping.max }
        : rangeOf(mapping.target);
    // A mapping onto a parameter that no longer exists resolves to nothing
    // rather than writing a value into a name: deleting a node should not leave
    // a knob silently doing damage.
    if (!range) continue;

    matched.push({
      mapping,
      value: range.min + (message.value / 127) * (range.max - range.min),
    });
  }
  return matched;
}

/**
 * Whether a transport mapping should fire.
 *
 * A button on a controller usually sends 127 on press and 0 on release, so
 * acting on every message would start and immediately stop the transport. Only
 * the press half counts.
 */
export function isTransportPress(message: MidiMessage): boolean {
  return message.type === "control_change" && message.value >= 64;
}
