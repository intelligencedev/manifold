import { beforeEach, describe, expect, it, vi } from "vitest";

// The api module boundary under test is the studio client; the shared axios
// instance below it is the seam that gets faked, so paths and payloads are
// asserted without a network.
const client = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn(),
}));

vi.mock("@/api/clientCore", () => ({ apiClient: client, baseURL: "/api" }));

import {
  createStudioProject,
  deleteStudioProject,
  getStudioProject,
  getStudioStatus,
  isStudioNotFound,
  isStudioVersionConflict,
  listStudioProjects,
  replaceStudioProject,
} from "@/api/studio";
import type { StudioDocument } from "@/types/studio";

function axiosErrorWithStatus(status: number) {
  return Object.assign(new Error(`request failed with status ${status}`), {
    isAxiosError: true,
    response: { status },
  });
}

const emptyDocument = {
  schema: 1,
  id: "song-1",
  name: "Song",
  manifold_project_id: "proj-1",
  settings: {
    sample_rate: 48000,
    ppq: 960,
    key: { root: 0, scale: "major" },
    loop: { start_tick: 0, end_tick: 0, enabled: false },
  },
  tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
  time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
  tracks: [],
  graph: { nodes: [], edges: [] },
  arrangement: { clips: [], markers: [], sections: [], automation: [] },
  assets: [],
  canvas: { nodes: {} },
  meta: { version: 1 },
} satisfies StudioDocument;

describe("studio api client", () => {
  beforeEach(() => {
    client.get.mockReset();
    client.post.mockReset();
    client.put.mockReset();
    client.delete.mockReset();
  });

  it("reads capabilities from /studio/status", async () => {
    client.get.mockResolvedValue({
      data: {
        enabled: true,
        default_export_format: "wav",
        export_formats: ["wav", "flac"],
        ffmpeg_available: false,
        cross_origin_isolation: false,
        max_asset_bytes: 536870912,
        upload_chunk_bytes: 8388608,
        gpu: {
          available: true,
          backend: "metal",
          adapter: "Apple M3 Max",
          software: false,
          reason: "",
        },
      },
    });

    const status = await getStudioStatus();

    expect(client.get).toHaveBeenCalledWith("/studio/status");
    expect(status.gpu.adapter).toBe("Apple M3 Max");
    expect(status.export_formats).toEqual(["wav", "flac"]);
  });

  it("unwraps the projects envelope and tolerates a null list", async () => {
    client.get.mockResolvedValueOnce({
      data: { projects: [{ id: "song-1", name: "Song", version: 3 }] },
    });
    expect(await listStudioProjects()).toHaveLength(1);
    expect(client.get).toHaveBeenCalledWith("/studio/projects");

    client.get.mockResolvedValueOnce({ data: { projects: null } });
    expect(await listStudioProjects()).toEqual([]);
  });

  it("creates a project from a name alone", async () => {
    client.post.mockResolvedValue({ data: { id: "song-2", name: "New" } });

    const created = await createStudioProject("New");

    expect(client.post).toHaveBeenCalledWith("/studio/projects", {
      name: "New",
    });
    expect(created.id).toBe("song-2");
  });

  it("escapes ids in the detail path", async () => {
    client.get.mockResolvedValue({
      data: { id: "a/b", document: emptyDocument },
    });

    await getStudioProject("a/b");

    expect(client.get).toHaveBeenCalledWith("/studio/projects/a%2Fb");
  });

  it("sends the document with its base version on replace", async () => {
    client.put.mockResolvedValue({ data: { id: "song-1", version: 4 } });

    const summary = await replaceStudioProject("song-1", emptyDocument, 3);

    expect(client.put).toHaveBeenCalledWith("/studio/projects/song-1", {
      document: emptyDocument,
      base_version: 3,
    });
    expect(summary.version).toBe(4);
  });

  it("deletes by id", async () => {
    client.delete.mockResolvedValue({ status: 204 });

    await deleteStudioProject("song-1");

    expect(client.delete).toHaveBeenCalledWith("/studio/projects/song-1");
  });

  it("distinguishes a version conflict from other failures", () => {
    expect(isStudioVersionConflict(axiosErrorWithStatus(409))).toBe(true);
    expect(isStudioVersionConflict(axiosErrorWithStatus(404))).toBe(false);
    expect(isStudioVersionConflict(axiosErrorWithStatus(500))).toBe(false);
    expect(isStudioVersionConflict(new Error("offline"))).toBe(false);
    expect(isStudioVersionConflict(null)).toBe(false);
  });

  it("recognises a missing project", () => {
    expect(isStudioNotFound(axiosErrorWithStatus(404))).toBe(true);
    expect(isStudioNotFound(axiosErrorWithStatus(409))).toBe(false);
  });
});
