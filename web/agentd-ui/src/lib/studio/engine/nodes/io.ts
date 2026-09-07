import type { NodeIO } from "../core/bus";
import type { EventQueue } from "../core/events";
import type { EngineNode, RenderContext } from "../core/node";
import { defineNode, eventPort } from "./registry";

/**
 * A track's entry point for notes.
 *
 * Every note a track plays arrives here — from a clip through the sequencer, or
 * from a key press through the live router — and leaves through its event
 * output towards the instrument, passing through any MIDI effects on the way.
 *
 * It looks like it does nothing, and in the engine it very nearly does: the
 * forwarding is the compiler's and the engine's business, because events are
 * queued per node rather than carried in buffers. What this node provides is a
 * *place* — one named point where a track's notes exist before an instrument
 * has interpreted them. Without it there is nowhere to insert a transposer, and
 * "the track's notes" means "whatever the instrument happened to receive".
 */
class TrackInNode implements EngineNode {
  process(_ctx: RenderContext, _io: NodeIO, _events: EventQueue): void {
    // Nothing. Events reaching this node are forwarded by the engine along its
    // event edges, before any node renders.
  }
}

defineNode({
  manifest: {
    type: "io.track_in",
    title: "Track In",
    category: "io",
    inputs: [eventPort("notes", "Notes from clips and live input")],
    outputs: [eventPort("out", "Notes on to the instrument")],
    description: "Where a track's notes enter the graph.",
    params: [],
  },
  create: () => new TrackInNode(),
});
