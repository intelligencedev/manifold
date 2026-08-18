/**
 * The node registry, with every node type registered.
 *
 * **Import from here, not from `./registry`.** Node types register themselves as
 * a side effect of their module being loaded, so a consumer that imports the
 * registry directly and forgets the three side-effect imports gets an empty
 * registry — and an empty registry is not an error, it is a graph where every
 * node type is unknown. That fails as silence in the engine and as "this build
 * does not know that node type" on the canvas, neither of which points at the
 * missing import.
 *
 * This barrel exists so that cannot happen: importing it registers everything.
 */
import "./gen";
import "./inst/polysynth";
import "./io";
import "./mod";
import "./mix";
import "./util";

export * from "./registry";
