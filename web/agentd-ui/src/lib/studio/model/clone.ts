/**
 * Deep copies of a project document.
 *
 * {@link applyOps} must not mutate its input: undo history holds earlier
 * documents, and JavaScript objects are references all the way down, so a
 * shallow copy would let a later edit silently rewrite the past.
 *
 * This is the mirror of Go's `internal/studio/ops/clone.go`, and it is written
 * out rather than done by a JSON round-trip for the same reason: the two
 * deliberately-opaque fields (`GraphNode.state` and `AssetRef.provenance`) are
 * shared by reference rather than rebuilt, which is safe because no operation
 * edits inside them — the operations that change node state replace the whole
 * value.
 */

import type { StudioProject } from "@/types/studio";

/**
 * Copies a list while preserving the distinction between "absent", `null` and
 * "empty".
 *
 * Go's nil slices encode as `null` (or, with `omitempty`, as an absent key)
 * while empty ones encode as `[]`. The difference is invisible when reading the
 * document but not to a structural comparison, which is what the undo
 * round-trip tests use — so collapsing the two would show up as "the inverse did
 * not restore the document" with no visible difference in the data.
 *
 * Elements are shallow-copied, which is what Go gets for free from value
 * semantics; callers copy the parts that nest deeper.
 */
export function cloneList<T>(items: T): T {
  if (!Array.isArray(items)) {
    // undefined stays undefined and null stays null, exactly as found.
    return items;
  }
  return items.map((item) => shallowCopy(item)) as unknown as T;
}

/** Copies a plain object one level deep; anything else passes through. */
function shallowCopy<T>(value: T): T {
  if (value === null || typeof value !== "object") {
    return value;
  }
  if (Array.isArray(value)) {
    return value.map((item) => shallowCopy(item)) as unknown as T;
  }
  return { ...(value as object) } as T;
}

/**
 * Copies a value structurally, preserving `null` and key presence.
 *
 * Used when an operation's arguments are written into the document: the caller
 * keeps ownership of the operation it submitted, and Go gets the same isolation
 * for free by decoding each operation's arguments into fresh values.
 */
export function deepCopy<T>(value: T): T {
  if (value === null || typeof value !== "object") {
    return value;
  }
  if (Array.isArray(value)) {
    return value.map((item) => deepCopy(item)) as unknown as T;
  }
  const out: Record<string, unknown> = {};
  for (const [key, item] of Object.entries(value as Record<string, unknown>)) {
    out[key] = deepCopy(item);
  }
  return out as T;
}

/** Deep-copies a project document. */
export function cloneProject(project: StudioProject): StudioProject {
  const out: StudioProject = { ...project };

  if (project.settings) {
    out.settings = { ...project.settings };
    if (project.settings.key) {
      out.settings.key = { ...project.settings.key };
    }
    if (project.settings.loop) {
      out.settings.loop = { ...project.settings.loop };
    }
  }

  out.tempo_map = cloneList(project.tempo_map);
  out.time_signatures = cloneList(project.time_signatures);
  // AssetRef.provenance is opaque and shared by reference, as in Go.
  out.assets = cloneList(project.assets);

  out.tracks = cloneList(project.tracks);
  if (Array.isArray(out.tracks)) {
    out.tracks.forEach((track, i) => {
      const source = project.tracks[i];
      if (source.nodes) {
        track.nodes = { ...source.nodes };
      }
      if (source.input) {
        track.input = { ...source.input };
        track.input.channels = cloneList(source.input.channels);
      }
    });
  }

  if (project.graph) {
    out.graph = { ...project.graph };
    out.graph.nodes = cloneList(project.graph.nodes);
    if (Array.isArray(out.graph.nodes)) {
      out.graph.nodes.forEach((node, i) => {
        const source = project.graph.nodes[i];
        if (source.params) {
          node.params = { ...source.params };
        }
        // `state` stays shared by reference: it is opaque, and the operations
        // that change it replace the whole value.
      });
    }
    out.graph.edges = cloneList(project.graph.edges);
    if (Array.isArray(out.graph.edges)) {
      out.graph.edges.forEach((edge, i) => {
        const source = project.graph.edges[i];
        if (source.from) {
          edge.from = { ...source.from };
        }
        if (source.to) {
          edge.to = { ...source.to };
        }
      });
    }
  }

  if (project.arrangement) {
    out.arrangement = { ...project.arrangement };
    out.arrangement.clips = cloneList(project.arrangement.clips);
    if (Array.isArray(out.arrangement.clips)) {
      out.arrangement.clips.forEach((clip, i) => {
        const source = project.arrangement.clips[i];
        if (source.loop) {
          clip.loop = { ...source.loop };
        }
        if (source.audio) {
          clip.audio = { ...source.audio };
        }
        if (source.midi) {
          clip.midi = { ...source.midi };
          clip.midi.notes = cloneList(source.midi.notes);
          if (source.midi.cc) {
            clip.midi.cc = cloneList(source.midi.cc);
            source.midi.cc.forEach((lane, j) => {
              const copied = clip.midi?.cc?.[j];
              if (copied) {
                copied.points = cloneList(lane.points);
              }
            });
          }
        }
      });
    }

    out.arrangement.markers = cloneList(project.arrangement.markers);
    out.arrangement.sections = cloneList(project.arrangement.sections);

    out.arrangement.automation = cloneList(project.arrangement.automation);
    if (Array.isArray(out.arrangement.automation)) {
      out.arrangement.automation.forEach((lane, i) => {
        lane.points = cloneList(project.arrangement.automation[i].points);
      });
    }
  }

  if (project.canvas) {
    out.canvas = { ...project.canvas };
    if (project.canvas.nodes) {
      const nodes: Record<string, (typeof project.canvas.nodes)[string]> = {};
      for (const [id, node] of Object.entries(project.canvas.nodes)) {
        nodes[id] = { ...node };
      }
      out.canvas.nodes = nodes;
    }
  }

  // Meta.tags is shared by reference, matching Go's struct copy: no operation
  // touches it.
  if (project.meta) {
    out.meta = { ...project.meta };
  }

  return out;
}
