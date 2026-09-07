import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/vue";
import { beforeEach, describe, expect, it, vi } from "vitest";

const apiMocks = vi.hoisted(() => ({
  listStudioProjects: vi.fn(),
  getStudioStatus: vi.fn(),
  createStudioProject: vi.fn(),
  deleteStudioProject: vi.fn(),
}));

const dialogMocks = vi.hoisted(() => ({
  promptDialog: vi.fn(),
  confirmDialog: vi.fn(),
}));

const routerMocks = vi.hoisted(() => ({ push: vi.fn(async () => {}) }));

vi.mock("@/api/studio", () => apiMocks);
vi.mock("@/lib/dialogs", () => dialogMocks);
vi.mock("vue-router", async () => {
  const actual =
    await vi.importActual<typeof import("vue-router")>("vue-router");
  return { ...actual, useRouter: () => routerMocks };
});

import StudioHomeView from "@/views/studio/StudioHomeView.vue";

const status = {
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
};

function renderView() {
  return render(StudioHomeView, {
    global: {
      plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }]],
    },
  });
}

describe("StudioHomeView", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    apiMocks.getStudioStatus.mockResolvedValue(status);
  });

  it("lists projects and reports host capabilities", async () => {
    apiMocks.listStudioProjects.mockResolvedValue([
      {
        id: "song-1",
        name: "Night Drive",
        manifold_project_id: "proj-1",
        version: 3,
        created_at: "2026-08-16T10:00:00Z",
        updated_at: "2026-08-16T11:00:00Z",
      },
    ]);

    renderView();

    expect(await screen.findByText("Night Drive")).toBeTruthy();
    // The capability line is what proves /status is wired, not just /projects.
    expect(await screen.findByText(/Apple M3 Max/)).toBeTruthy();
    expect(screen.getByText(/ffmpeg missing/)).toBeTruthy();
  });

  it("opens a project when its row is activated", async () => {
    apiMocks.listStudioProjects.mockResolvedValue([
      {
        id: "song-1",
        name: "Night Drive",
        manifold_project_id: "proj-1",
        version: 3,
        created_at: "2026-08-16T10:00:00Z",
        updated_at: "2026-08-16T11:00:00Z",
      },
    ]);

    renderView();
    await fireEvent.click(await screen.findByText("Night Drive"));

    expect(routerMocks.push).toHaveBeenCalledWith({
      name: "studio-project",
      params: { projectId: "song-1" },
    });
  });

  it("shows an empty state when there are no projects", async () => {
    apiMocks.listStudioProjects.mockResolvedValue([]);

    renderView();

    expect(await screen.findByText(/No songs yet/i)).toBeTruthy();
    expect(screen.queryByTestId("studio-project-list")).toBeNull();
  });

  it("creates a project from the prompted name and opens it", async () => {
    apiMocks.listStudioProjects.mockResolvedValue([]);
    dialogMocks.promptDialog.mockResolvedValue("  Night Drive  ");
    apiMocks.createStudioProject.mockResolvedValue({
      id: "song-2",
      name: "Night Drive",
      manifold_project_id: "proj-2",
      version: 1,
      created_at: "2026-08-16T12:00:00Z",
      updated_at: "2026-08-16T12:00:00Z",
    });

    renderView();
    await fireEvent.click(
      await screen.findByRole("button", { name: /New song/i }),
    );

    await waitFor(() => {
      expect(apiMocks.createStudioProject).toHaveBeenCalledWith("Night Drive");
      expect(routerMocks.push).toHaveBeenCalledWith({
        name: "studio-project",
        params: { projectId: "song-2" },
      });
    });
  });

  it("does not create anything when the name prompt is cancelled", async () => {
    apiMocks.listStudioProjects.mockResolvedValue([]);
    dialogMocks.promptDialog.mockResolvedValue(null);

    renderView();
    await fireEvent.click(
      await screen.findByRole("button", { name: /New song/i }),
    );

    await waitFor(() => expect(dialogMocks.promptDialog).toHaveBeenCalled());
    expect(apiMocks.createStudioProject).not.toHaveBeenCalled();
  });

  it("deletes only after the confirmation is accepted", async () => {
    apiMocks.listStudioProjects.mockResolvedValue([
      {
        id: "song-1",
        name: "Night Drive",
        manifold_project_id: "proj-1",
        version: 3,
        created_at: "2026-08-16T10:00:00Z",
        updated_at: "2026-08-16T11:00:00Z",
      },
    ]);
    dialogMocks.confirmDialog.mockResolvedValue(false);

    renderView();
    await fireEvent.click(
      await screen.findByRole("button", { name: /Delete Night Drive/i }),
    );

    await waitFor(() => expect(dialogMocks.confirmDialog).toHaveBeenCalled());
    expect(apiMocks.deleteStudioProject).not.toHaveBeenCalled();

    dialogMocks.confirmDialog.mockResolvedValue(true);
    apiMocks.deleteStudioProject.mockResolvedValue(undefined);
    await fireEvent.click(
      screen.getByRole("button", { name: /Delete Night Drive/i }),
    );

    await waitFor(() =>
      expect(apiMocks.deleteStudioProject).toHaveBeenCalledWith("song-1"),
    );
  });
});
