import { createApp } from "vue";
import { VueQueryPlugin } from "@tanstack/vue-query";
import { queryClient } from "../setupTests";
import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { FileEntry, ProjectSummary } from "@/api/client";
import { useProjectsStore } from "@/stores/projects";

const apiMocks = vi.hoisted(() => ({
  listProjects: vi.fn(),
  createDir: vi.fn(),
  getUserPreferences: vi.fn(),
  listProjectTree: vi.fn(async (): Promise<FileEntry[]> => []),
  setActiveProject: vi.fn(async () => {}),
  unmountProject: vi.fn(async () => {}),
  deleteProject: vi.fn(async () => {}),
}));

vi.mock("@/api/client", () => ({
  listProjects: apiMocks.listProjects,
  setActiveProject: apiMocks.setActiveProject,
  unmountProject: apiMocks.unmountProject,
  deleteProject: apiMocks.deleteProject,
  createProject: vi.fn(),
  listProjectTree: apiMocks.listProjectTree,
  deletePath: vi.fn(),
  createDir: apiMocks.createDir,
  moveProjectPath: vi.fn(),
  fetchProjectFileText: vi.fn(),
  saveProjectFileText: vi.fn(),
  getUserPreferences: apiMocks.getUserPreferences,
}));

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("projects store registration", () => {
  beforeEach(() => {
    const pinia = createPinia();
    createApp({}).use(pinia).use(VueQueryPlugin, { queryClient });
    setActivePinia(pinia);
    apiMocks.listProjects.mockReset();
    apiMocks.listProjectTree.mockReset();
    apiMocks.listProjectTree.mockResolvedValue([]);
    apiMocks.setActiveProject.mockClear();
    apiMocks.unmountProject.mockClear();
    apiMocks.deleteProject.mockClear();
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
  const project = (id: string): ProjectSummary => ({
    id,
    name: id,
    mounted: true,
    createdAt: "",
    updatedAt: "",
    files: 0,
    sizeBytes: 0,
  });

  it("coalesces plain reads with usage, ignores a late list after a newer empty result", async () => {
    const store = useProjectsStore();
    const old = deferred<ProjectSummary[]>();
    const fresh = deferred<ProjectSummary[]>();
    apiMocks.listProjects
      .mockReturnValueOnce(old.promise)
      .mockReturnValueOnce(fresh.promise);
    const first = store.refresh({ includeUsage: false });
    const second = store.refresh();
    const third = store.refresh({ includeUsage: false });
    expect(apiMocks.listProjects).toHaveBeenCalledTimes(2);
    fresh.resolve([]);
    await Promise.all([second, third]);
    old.resolve([project("stale")]);
    await first;
    expect(store.projects).toEqual([]);
    expect(store.currentProjectId).toBe("");
  });
  it("does not drop loading state or show an error when a superseded read fails", async () => {
    const store = useProjectsStore();
    const old = deferred<ProjectSummary[]>();
    const fresh = deferred<ProjectSummary[]>();
    apiMocks.listProjects
      .mockReturnValueOnce(old.promise)
      .mockReturnValueOnce(fresh.promise);
    const first = store.refresh();
    const next = store.refresh({ force: true });
    old.reject(new Error("no longer relevant"));
    await first;
    expect(store.loading).toBe(true);
    expect(store.error).toBeNull();
    fresh.resolve([project("ok")]);
    await next;
    expect(store.currentProjectId).toBe("ok");
    expect(store.loading).toBe(false);
  });
  it("clears an obsolete selection when the last project disappears", async () => {
    const store = useProjectsStore();
    apiMocks.listProjects
      .mockResolvedValueOnce([project("removed")])
      .mockResolvedValueOnce([]);
    await store.refresh();
    await store.refresh();
    expect(store.currentProjectId).toBe("");
  });
  it("cannot resurrect a tree after unmount and immediate remount", async () => {
    const store = useProjectsStore();
    const item = project("same");
    store.registerProject(item);
    await store.setCurrent(item.id);
    const old = deferred<FileEntry[]>();
    apiMocks.listProjectTree
      .mockReturnValueOnce(old.promise)
      .mockResolvedValueOnce([]);
    apiMocks.listProjects.mockResolvedValueOnce([]);
    const first = store.ensureTree();
    await store.applyUnmountedProject(item.id);
    store.registerProject(item);
    await store.setCurrent(item.id);
    const second = store.ensureTree();
    old.resolve([
      { name: "stale", path: "stale", isDir: false, sizeBytes: 1, modTime: "" },
    ]);
    await Promise.all([first, second]);
    expect(apiMocks.listProjectTree).toHaveBeenCalledTimes(2);
    expect(store.treeByPath["same:."]).toEqual([]);
  });

  it("invalidates the original parent when a file operation spans project selection", async () => {
    const store = useProjectsStore();
    await store.setCurrent("first");
    await store.ensureTree();
    const saving = deferred<void>();
    apiMocks.createDir.mockReturnValueOnce(saving.promise);
    const write = store.makeDir("new");
    await store.setCurrent("second");
    saving.resolve();
    await write;
    expect(apiMocks.listProjectTree).toHaveBeenCalledTimes(1);
    expect(store.treeByPath["first:."]).toBeUndefined();
  });
  it("orders overlapping preference saves without delaying the active UI selection", async () => {
    const store = useProjectsStore();
    const pending = deferred<void>();
    apiMocks.setActiveProject.mockImplementationOnce(() => pending.promise);
    const first = store.setCurrent("first");
    await Promise.resolve();
    const second = store.setCurrent("second");
    await Promise.resolve();
    expect(store.currentProjectId).toBe("second");
    expect(apiMocks.setActiveProject).toHaveBeenCalledTimes(1);
    pending.resolve();
    await Promise.all([first, second]);
    expect(apiMocks.setActiveProject).toHaveBeenLastCalledWith("second");
  });

  it("allows retry without disclosing a storage error", async () => {
    const store = useProjectsStore();
    apiMocks.setActiveProject.mockRejectedValueOnce(new Error("sensitive path"));
    await store.setCurrent("first");
    expect(store.preferenceError).toContain("save");
    expect(store.preferenceError).not.toContain("sensitive");
    await store.setCurrent("first");
    expect(store.preferenceError).toBe("");
  });

  it("preserves a manual selection over a delayed preference", async () => {
    const store = useProjectsStore();
    store.registerProject(project("first"));
    store.registerProject(project("second"));
    const saved = deferred<{ activeProjectId: string }>();
    apiMocks.getUserPreferences.mockReturnValueOnce(saved.promise);
    const init = store.initFromPreferences();
    await store.setCurrent("second");
    saved.resolve({ activeProjectId: "first" });
    await init;
    expect(store.currentProjectId).toBe("second");
  });
  it("aborts pending reads and drops catalog, selection and tree for profile recovery", async () => {
    const store = useProjectsStore();
    const pending = deferred<ProjectSummary[]>();
    apiMocks.listProjects
      .mockResolvedValueOnce([project("old")])
      .mockReturnValueOnce(pending.promise);
    await store.refresh();
    await store.ensureTree();
    const reading = store.refresh();
    const signal = apiMocks.listProjects.mock.calls[1][0].signal;
    store.$dispose();
    expect(signal.aborted).toBe(true);
    const recovered = useProjectsStore();
    pending.resolve([project("late")]);
    await reading;
    expect(recovered.projects).toEqual([]);
    expect(recovered.treeByPath).toEqual({});
    expect(recovered.currentProjectId).toBe("");
  });
  it("holds the last successful list on failure and allows a retry", async () => {
    const store = useProjectsStore();
    apiMocks.listProjects
      .mockResolvedValueOnce([project("old")])
      .mockRejectedValueOnce(new Error("private path"))
      .mockResolvedValueOnce([]);
    await store.refresh();
    await store.refresh();
    expect(store.projects).toEqual([project("old")]);
    expect(store.error).toBe("Failed to load projects");
    await store.refresh();
    expect(store.error).toBeNull();
    expect(store.projects).toEqual([]);
  });

  it("deletes a managed project immediately and refuses mounted projects", async () => {
    const managed: ProjectSummary = {
      ...project("managed-1"),
      mounted: false,
    };
    const mounted: ProjectSummary = {
      ...project("mounted-1"),
      mounted: true,
      rootPath: "/tmp/code",
    };
    apiMocks.listProjects
      .mockResolvedValueOnce([managed, mounted])
      .mockResolvedValueOnce([mounted]);

    const store = useProjectsStore();
    await store.refresh();
    await store.setCurrent(managed.id);

    await store.deleteProject(mounted.id);
    expect(apiMocks.deleteProject).not.toHaveBeenCalled();

    await store.deleteProject(managed.id);
    expect(apiMocks.deleteProject).toHaveBeenCalledWith(managed.id);
    expect(store.projects).toEqual([mounted]);
    expect(store.currentProjectId).toBe(mounted.id);
  });
});
