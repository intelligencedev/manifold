import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { FileEntry, ProjectSummary } from "@/api/client";
import { useProjectsStore } from "@/stores/projects";

const apiMocks = vi.hoisted(() => ({
  listProjects: vi.fn(),
  listProjectTree: vi.fn(async (): Promise<FileEntry[]> => []),
  setActiveProject: vi.fn(async () => {}),
  unmountProject: vi.fn(async () => {}),
}));

vi.mock("@/api/client", () => ({
  listProjects: apiMocks.listProjects,
  setActiveProject: apiMocks.setActiveProject,
  unmountProject: apiMocks.unmountProject,
  createProject: vi.fn(),
  listProjectTree: apiMocks.listProjectTree,
  deletePath: vi.fn(),
  createDir: vi.fn(),
  moveProjectPath: vi.fn(),
  fetchProjectFileText: vi.fn(),
  saveProjectFileText: vi.fn(),
  getUserPreferences: vi.fn(async () => null),
}));

describe("projects store registration", () => {
  beforeEach(() => {
    setActivePinia(createPinia());
    apiMocks.listProjects.mockReset();
    apiMocks.listProjectTree.mockReset();
    apiMocks.listProjectTree.mockResolvedValue([]);
    apiMocks.setActiveProject.mockClear();
    apiMocks.unmountProject.mockClear();
  });

  it("keeps a newly registered mount visible across a forced refresh race", async () => {
    const mounted: ProjectSummary = {
      id: "mounted-1",
      name: "Code",
      createdAt: "2026-07-21T00:00:00Z",
      updatedAt: "2026-07-21T00:00:00Z",
      sizeBytes: 0,
      files: 0,
      mounted: true,
      rootPath: "/tmp/code",
    };
    let resolveStale!: (projects: ProjectSummary[]) => void;
    apiMocks.listProjects
      .mockImplementationOnce(
        () =>
          new Promise<ProjectSummary[]>((resolve) => {
            resolveStale = resolve;
          }),
      )
      .mockResolvedValueOnce([])
      .mockResolvedValueOnce([mounted]);

    const store = useProjectsStore();
    const staleRefresh = store.refresh({ includeUsage: false });
    store.registerProject(mounted);
    await store.setCurrent(mounted.id);

    expect(store.projects).toEqual([mounted]);
    expect(store.currentProjectId).toBe(mounted.id);

    const forcedRefresh = store.refresh({ includeUsage: true, force: true });
    resolveStale([]);
    await Promise.all([staleRefresh, forcedRefresh]);

    expect(store.projects).toEqual([mounted]);
    expect(store.currentProjectId).toBe(mounted.id);
    expect(apiMocks.listProjects).toHaveBeenCalledTimes(2);

    await store.refresh({ includeUsage: false, force: true });
    expect(store.projects).toEqual([mounted]);
    expect(store.currentProjectId).toBe(mounted.id);
    expect(apiMocks.listProjects).toHaveBeenCalledTimes(3);
  });

  it("removes an unmounted project immediately and ignores a stale catalog response", async () => {
    const mounted: ProjectSummary = {
      id: "mounted-1",
      name: "Code",
      createdAt: "2026-07-21T00:00:00Z",
      updatedAt: "2026-07-21T00:00:00Z",
      sizeBytes: 0,
      files: 0,
      mounted: true,
      rootPath: "/tmp/code",
    };
    const fallback: ProjectSummary = {
      id: "mounted-2",
      name: "Notes",
      createdAt: "2026-07-21T00:00:00Z",
      updatedAt: "2026-07-21T00:00:00Z",
      sizeBytes: 0,
      files: 0,
      mounted: true,
      rootPath: "/tmp/notes",
    };
    let resolveStale!: (projects: ProjectSummary[]) => void;
    let resolveFresh!: (projects: ProjectSummary[]) => void;
    apiMocks.listProjects
      .mockImplementationOnce(
        () =>
          new Promise<ProjectSummary[]>((resolve) => {
            resolveStale = resolve;
          }),
      )
      .mockImplementationOnce(
        () =>
          new Promise<ProjectSummary[]>((resolve) => {
            resolveFresh = resolve;
          }),
      );

    const store = useProjectsStore();
    store.registerProject(fallback);
    store.registerProject(mounted);
    await store.setCurrent(mounted.id);
    const staleRefresh = store.refresh({ includeUsage: false, force: true });

    await store.unmount(mounted.id);
    expect(apiMocks.unmountProject).toHaveBeenCalledWith(mounted.id);
    expect(store.projects).toEqual([fallback]);
    expect(store.currentProjectId).toBe(fallback.id);
    expect(apiMocks.setActiveProject).toHaveBeenLastCalledWith(fallback.id);

    resolveStale([mounted, fallback]);
    await staleRefresh;
    expect(store.projects).toEqual([fallback]);

    resolveFresh([fallback]);
    await vi.waitFor(() => {
      expect(apiMocks.listProjects).toHaveBeenCalledTimes(2);
      expect(store.projects).toEqual([fallback]);
    });
  });

  it("refreshes a cached directory when inspecting it after an external write", async () => {
    const store = useProjectsStore();
    await store.setCurrent("mounted-1");
    apiMocks.listProjectTree.mockResolvedValueOnce([]).mockResolvedValueOnce([
      {
        name: "agent-created.md",
        path: "agent-created.md",
        isDir: false,
        sizeBytes: 12,
        modTime: "2026-08-04T00:00:00Z",
      },
    ]);

    await store.ensureTree(".");
    await store.ensureTree(".", { force: true });

    expect(apiMocks.listProjectTree).toHaveBeenCalledTimes(2);
    expect(store.treeByPath["mounted-1:."]).toEqual([
      expect.objectContaining({ name: "agent-created.md" }),
    ]);
  });
});
