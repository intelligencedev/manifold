/**
 * The MIME type a palette drag carries.
 *
 * In its own module because both the palette and the canvas need it and neither
 * should import the other — a component importing a sibling for one constant is
 * how a UI ends up with a cycle. It is also what lets the canvas ignore drags
 * that came from somewhere else entirely, such as a file being dropped on the
 * window.
 */
export const NODE_DRAG_TYPE = "application/studio-node-type";
