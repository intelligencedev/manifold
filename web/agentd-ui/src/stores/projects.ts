import { defineStore } from "pinia";
import { computed, onScopeDispose, reactive, ref } from "vue";
import { skipToken, useQuery, useQueryClient } from "@tanstack/vue-query";
import type { ProjectSummary, FileEntry } from "@/api/client";
import {
  listProjects,
  createProject,
  unmountProject,
  deleteProject as deleteProjectApi,
  listProjectTree,
  deletePath,
  createDir,
  moveProjectPath,
  fetchProjectFileText,
  saveProjectFileText,
  setActiveProject,
  getUserPreferences,
} from "@/api/client";

export const useProjectsStore = defineStore("projects", () => {
  // Both list variants describe the same mounts. A usage request can serve
  // a plain reader, but an in-flight plain request must be upgraded.
  const client = useQueryClient();
  const queryKey = ["projectCatalog"] as const;
  const catalog = useQuery<ProjectSummary[]>({
    queryKey,
    queryFn: skipToken,
    enabled: false,
  });
  const loading = computed(() => catalog.isFetching.value);
  const error = computed(() =>
    catalog.isError.value ? "Failed to load projects" : null,
  );
  const currentProjectId = ref("");
  const treeByPath = ref<Record<string, FileEntry[]>>({});
  const treeRequests = new Map<string, Promise<FileEntry[]>>();
  const registeredProjects = reactive(new Map<string, ProjectSummary>());
  const unmountedProjectIDs = reactive(new Set<string>());
  const projects = computed(() => [
    ...registeredProjects.values(),
    ...(catalog.data.value ?? []).filter(
      (item) =>
        !unmountedProjectIDs.has(item.id) && !registeredProjects.has(item.id),
    ),
  ]);
  let request:
    | { includeUsage: boolean; promise: Promise<ProjectSummary[]> }
    | undefined;
  let selection = 0;
  let disposed = false;
  onScopeDispose(() => {
    disposed = true;
    request = undefined;
    selection++;
    treeRequests.clear();
    treeByPath.value = {};
    currentProjectId.value = "";
    client.removeQueries({ queryKey, exact: true });
  });

  async function refresh(
    options: { includeUsage?: boolean; force?: boolean } = {},
  ) {
    if (disposed) return [];
    const includeUsage = options.includeUsage ?? true;
    if (request && !options.force && (!includeUsage || request.includeUsage))
      return request.promise;
    if (request) void client.cancelQueries({ queryKey, exact: true });
    const promise = client
      .fetchQuery({
        queryKey,
        queryFn: ({ signal }) => listProjects({ includeUsage, signal }),
        staleTime: 0,
        retry: false,
        networkMode: "always",
      })
      .then((list) => {
        if (request?.promise !== promise) return projects.value;
        // A successful list is the only acknowledgement of an overlay.
        const ids = new Set(list.map((item) => item.id));
        for (const id of registeredProjects.keys())
          if (ids.has(id)) registeredProjects.delete(id);
        for (const id of unmountedProjectIDs)
          if (!ids.has(id)) unmountedProjectIDs.delete(id);
        if (
          !projects.value.some((item) => item.id === currentProjectId.value)
        ) {
          currentProjectId.value = projects.value[0]?.id ?? "";
        }
        return projects.value;
      })
      .catch(() => projects.value)
      .finally(() => {
        if (request?.promise === promise) request = undefined;
      });
    request = { includeUsage, promise };
    return promise;
  }

  async function ensureProjects() {
    if (projects.value.length) return projects.value;
    return refresh({ includeUsage: false });
  }

  const preferenceError = ref("");
  let pendingSave = Promise.resolve();
  function setCurrent(id: string) {
    if (disposed) return Promise.resolve();
    const version = ++selection;
    currentProjectId.value = id;
    preferenceError.value = "";
    // Keep the UI responsive but commit in order. A slow write for the
    // previous project must not become the next launch's selection.
    pendingSave = pendingSave.then(async () => {
      if (disposed) return;
      try {
        await setActiveProject(id);
      } catch {
        if (version === selection)
          preferenceError.value = "Could not save this project selection.";
      }
    });
    return pendingSave;
  }

  async function initFromPreferences() {
    if (disposed || selection !== 0) return;
    try {
      const prefs = await getUserPreferences();
      if (selection !== 0 || disposed) return;
      if (
        prefs?.activeProjectId &&
        projects.value.some((p) => p.id === prefs.activeProjectId)
      ) {
        currentProjectId.value = prefs.activeProjectId;
      }
      preferenceError.value = "";
    } catch {
      if (selection === 0 && !disposed)
        preferenceError.value = "Could not load the last project.";
    }
  }

  async function ensureTree(path = ".", options: { force?: boolean } = {}) {
    const id = currentProjectId.value;
    if (!id) return [];
    const clean = normalizePath(path);
    const key = `${id}:${clean}`;
    if (!options.force && treeByPath.value[key]) {
      return treeByPath.value[key];
    }
    let request = treeRequests.get(key);
    if (!request) {
      request = listProjectTree(id, clean)
        .then((entries) => {
          if (treeRequests.get(key) !== request) return [];
          treeByPath.value[key] = entries;
          return entries;
        })
        .finally(() => {
          if (treeRequests.get(key) === request) treeRequests.delete(key);
        });
      treeRequests.set(key, request);
    }
    return request;
  }

  // Never refresh the newly selected project on completion of an old write.
  async function changedDirectory(id: string, path: string) {
    if (disposed) return;
    const key = id + ":" + path;
    treeRequests.delete(key);
    delete treeByPath.value[key];
    if (currentProjectId.value === id) await ensureTree(path, { force: true });
  }

  async function makeDir(path: string) {
    const id = currentProjectId.value;
    if (!id) return;
    await createDir(id, path);
    await changedDirectory(id, parentPath(path));
  }

  async function removePath(path: string) {
    const id = currentProjectId.value;
    if (!id) return;
    await deletePath(id, path);
    invalidateCachedSubtree(id, path);
    await changedDirectory(id, parentPath(path));
  }

  function normalizePath(path: string) {
    const trimmed = path.trim();
    if (!trimmed || trimmed === ".") return ".";
    const withoutLeading = trimmed.replace(/^\.?\/+/, "");
    const collapsed = withoutLeading.replace(/\/{2,}/g, "/");
    const withoutTrailing = collapsed.replace(/\/+$/, "");
    return withoutTrailing || ".";
  }

  function invalidateCachedSubtree(projectID: string, prefix: string) {
    if (!prefix) return;
    const cleanPrefix = normalizePath(prefix);
    const keyPrefix = `${projectID}:${cleanPrefix}`;
    for (const key of [
      ...Object.keys(treeByPath.value),
      ...treeRequests.keys(),
    ]) {
      if (key === keyPrefix || key.startsWith(`${keyPrefix}/`)) {
        treeRequests.delete(key);
        delete treeByPath.value[key];
      }
    }
  }

  function parentPath(path: string) {
    const clean = normalizePath(path);
    if (clean === "." || clean === "") return ".";
    const idx = clean.lastIndexOf("/");
    if (idx === -1) return ".";
    const parent = clean.slice(0, idx);
    return parent || ".";
  }

  function fileName(path: string) {
    const clean = normalizePath(path);
    if (clean === "." || clean === "") return "";
    const idx = clean.lastIndexOf("/");
    if (idx === -1) return clean;
    return clean.slice(idx + 1);
  }

  async function movePath(from: string, to: string) {
    if (!currentProjectId.value) return;
    const projectID = currentProjectId.value;
    const src = normalizePath(from);
    const dest = normalizePath(to);
    if (!src || src === "." || !dest || dest === ".") return;
    if (src === dest) return;
    await moveProjectPath(projectID, src, dest);
    const srcParent = parentPath(src);
    const destParent = parentPath(dest);
    invalidateCachedSubtree(projectID, src);
    invalidateCachedSubtree(projectID, dest);
    await Promise.all(
      [...new Set([srcParent, destParent])].map((dir) =>
        changedDirectory(projectID, dir),
      ),
    );
  }

  async function readTextFile(path: string) {
    if (!currentProjectId.value) return "";
    const clean = normalizePath(path);
    return fetchProjectFileText(currentProjectId.value, clean);
  }

  async function writeTextFile(path: string, content: string) {
    if (!currentProjectId.value) return;
    const clean = normalizePath(path);
    const name = fileName(clean);
    if (!name) return;
    const dir = parentPath(clean);
    const id = currentProjectId.value;
    await saveProjectFileText(id, dir, name, content);
    await changedDirectory(id, dir);
  }

  async function create(name: string) {
    const p = await createProject(name);
    if (disposed) return;
    registerProject(p);
    // Set as current and persist preference
    await setCurrent(p.id);
  }

  function registerProject(project: ProjectSummary) {
    unmountedProjectIDs.delete(project.id);
    registeredProjects.set(project.id, project);
  }

  async function applyRemovedProject(projectID: string) {
    unmountedProjectIDs.add(projectID);
    registeredProjects.delete(projectID);
    for (const key of [
      ...Object.keys(treeByPath.value),
      ...treeRequests.keys(),
    ]) {
      if (key.startsWith(`${projectID}:`)) {
        treeRequests.delete(key);
        delete treeByPath.value[key];
      }
    }
    if (currentProjectId.value === projectID) {
      await setCurrent(projects.value[0]?.id ?? "");
    }
    void refresh({ includeUsage: false, force: true });
  }

  async function applyUnmountedProject(projectID: string) {
    const project = projects.value.find(
      (candidate) => candidate.id === projectID,
    );
    if (!project?.mounted) return;
    await applyRemovedProject(projectID);
  }

  async function unmount(projectID: string) {
    const project = projects.value.find(
      (candidate) => candidate.id === projectID,
    );
    if (!project?.mounted) return;

    await unmountProject(projectID);
    await applyUnmountedProject(projectID);
  }

  async function deleteProject(projectID: string) {
    const project = projects.value.find(
      (candidate) => candidate.id === projectID,
    );
    if (!project || project.mounted) return;

    await deleteProjectApi(projectID);
    await applyRemovedProject(projectID);
  }

  return {
    // state
    projects,
    loading,
    error,
    currentProjectId,
    preferenceError,
    treeByPath,
    // actions
    refresh,
    ensureProjects,
    setCurrent,
    ensureTree,
    makeDir,
    removePath,
    movePath,
    readTextFile,
    writeTextFile,
    create,
    registerProject,
    applyUnmountedProject,
    unmount,
    deleteProject,
    initFromPreferences,
  };
});
