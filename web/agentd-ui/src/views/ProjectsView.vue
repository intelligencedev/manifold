<script setup lang="ts">
import {
  computed,
  defineAsyncComponent,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  watch,
} from "vue";

import { useProjectsStore } from "@/stores/projects";
import { projectFileUrl } from "@/api/client";
import Panel from "@/components/ui/Panel.vue";
import GlassCard from "@/components/ui/GlassCard.vue";
import Pill from "@/components/ui/Pill.vue";
import AppButton from "@/components/ui/AppButton.vue";
import MSegmented from "@/components/ui/MSegmented.vue";
import ProjectChanges from "@/components/projects/ProjectChanges.vue";
import FileTree from "@/components/FileTree.vue";
import DropdownSelect from "@/components/DropdownSelect.vue";
import SolarTrashIcon from "@/components/icons/SolarTrash.vue";
import type { DropdownOption } from "@/types/dropdown";
import {
  connectNativeProjectFolderDrop,
  selectAndMountNativeProject,
  unmountNativeProject,
} from "@/lib/nativeProjectMounts";
import {
  isDesktop as inDesktopWindow,
  type MountedProject,
} from "@/lib/native";
import { alertDialog, confirmDialog, promptDialog } from "@/composables/dialogs";

const isDesktop = inDesktopWindow();

const fieldClass =
  "halo-focus rounded-md border border-[rgb(var(--line-strong))] bg-surface px-3 py-2 text-sm text-foreground outline-none placeholder:text-faint-foreground";

const store = useProjectsStore();
const newProjectName = ref("");
const creatingProject = ref(false);
const newProjectInput = ref<HTMLInputElement | null>(null);
const projectError = ref("");
const unmountingProject = ref(false);
const deletingProject = ref(false);
const mountingDroppedProject = ref(false);
const treeRef = ref<InstanceType<typeof FileTree> | null>(null);
const splitPaneRef = ref<HTMLElement | null>(null);
const MarkdownPreview = defineAsyncComponent(
  () => import("@/components/projects/MarkdownPreview.vue"),
);
const cwd = ref(".");
const selectedFile = ref<string>("");
const editorContent = ref("");
const editorDirty = ref(false);
const editorLoading = ref(false);
const editorSaving = ref(false);
const editorError = ref("");
const previewMode = ref<"raw" | "markdown">("raw");
const changesOpen = ref(false);
const explorerOpen = ref(true);
const leftPaneWidth = ref(33);
const parentFolder = computed(
  () => cwd.value.split("/").slice(0, -1).join("/") || ".",
);
const isResizingPanes = ref(false);
const allowedTextExtensions = [
  ".txt",
  ".md",
  ".log",
  ".json",
  ".js",
  ".ts",
  ".go",
  ".py",
  ".java",
  ".c",
  ".cpp",
  ".yml",
  ".yaml",
  ".toml",
  ".ini",
  ".sh",
  ".csv",
];
const isTextFile = computed(() => isTextFilePath(selectedFile.value));
const isMarkdownFile = computed(() =>
  /\.(md|markdown)$/i.test(selectedFile.value),
);
const leftPaneStyle = computed(() => ({
  flexBasis: `${leftPaneWidth.value}%`,
}));
const previewUrl = computed(() => {
  if (!store.currentProjectId || !selectedFile.value) return "";
  return projectFileUrl(store.currentProjectId, selectedFile.value);
});
let disconnectNativeProjectFolderDrop: (() => void) | undefined;

onMounted(() => {
  disconnectNativeProjectFolderDrop = connectNativeProjectFolderDrop({
    mounted: activateMountedProject,
    failed: (message) => {
      projectError.value = message;
    },
    pending: (pending) => {
      mountingDroppedProject.value = pending;
      if (pending) projectError.value = "";
    },
  });
  void store.ensureProjects().then(async () => {
    await store.initFromPreferences();
    await store.ensureTree(cwd.value, { force: true });
    void store.refresh({ includeUsage: true });
  });
});

onBeforeUnmount(() => {
  disconnectNativeProjectFolderDrop?.();
  stopPaneResize();
});

const current = computed(
  () => store.projects.find((p) => p.id === store.currentProjectId) || null,
);
const entries = computed(
  () => store.treeByPath[`${store.currentProjectId}:${cwd.value}`] || [],
);

const projectOptions = computed<DropdownOption[]>(() =>
  store.projects.map((p) => ({
    id: p.id,
    label: p.name,
    value: p.id,
  })),
);

const selectedProjectId = computed({
  get: () => store.currentProjectId || "",
  set: (v: string) => {
    void store.setCurrent(v);
  },
});
const selectedCount = computed(() => treeRef.value?.checked?.size ?? 0);
const canDeleteSelectedItems = computed(() => selectedCount.value > 0);

function isTextFilePath(path: string) {
  if (!path) return false;
  const lower = path.toLowerCase();
  return allowedTextExtensions.some((ext) => lower.endsWith(ext));
}

async function mkdir() {
  const name = await promptDialog("Folder name?", { title: "New folder" });
  if (!name) return;
  const path = (cwd.value === "." ? "" : cwd.value + "/") + name;
  await store.makeDir(path);
  await store.ensureTree(cwd.value);
}

async function createFile() {
  const name = await promptDialog(
    "New file name? (Text files only, e.g. main.go or notes.txt)",
    { title: "New file" },
  );
  if (!name) return;
  if (name.includes("/") || name.includes("\\")) {
    await alertDialog("Please provide a file name without path separators.");
    return;
  }
  if (!isTextFilePath(name)) {
    await alertDialog(
      `Unsupported file type. Allowed: ${allowedTextExtensions.join(", ")}`,
    );
    return;
  }
  const path = (cwd.value === "." ? "" : cwd.value + "/") + name;
  await store.writeTextFile(path, "");
  await store.ensureTree(cwd.value);
  selectedFile.value = path;
}

async function bulkDelete() {
  const ids = Array.from(treeRef.value?.checked ?? new Set<string>());
  if (!ids.length) return;
  const confirmed = await confirmDialog(
    `Delete ${ids.length} item(s)? This cannot be undone.`,
    { title: "Delete items", confirmLabel: "Delete", destructive: true },
  );
  if (!confirmed) return;
  for (const p of ids) {
    await store.removePath(p);
    if (selectedFile.value === p) selectedFile.value = "";
  }
  treeRef.value?.clearChecks();
  await store.ensureTree(cwd.value);
}

async function openDir(path: string) {
  cwd.value = path || ".";
  await store.ensureTree(cwd.value, { force: true });
  selectedFile.value = "";
}

function startCreateProject() {
  if (isDesktop) {
    void mountProjectFolder();
    return;
  }
  creatingProject.value = true;
  void nextTick(() => newProjectInput.value?.focus());
}

async function mountProjectFolder() {
  projectError.value = "";
  try {
    const project = await selectAndMountNativeProject();
    if (!project) return;
    await activateMountedProject(project);
  } catch (error) {
    projectError.value =
      error instanceof Error ? error.message : "Failed to mount folder.";
  }
}

async function activateMountedProject(project: MountedProject) {
  store.registerProject(project);
  await store.setCurrent(project.id);
  cwd.value = ".";
  selectedFile.value = "";
  await store.ensureTree(".", { force: true });
}

async function unmountCurrentProject() {
  const project = current.value;
  if (!isDesktop || !project?.mounted || unmountingProject.value) return;

  projectError.value = "";
  unmountingProject.value = true;
  try {
    const unmounted = await unmountNativeProject(project.id, project.name);
    if (!unmounted) return;
    await store.applyUnmountedProject(project.id);
    cwd.value = ".";
    selectedFile.value = "";
    editorContent.value = "";
    editorDirty.value = false;
  } catch (error) {
    projectError.value =
      error instanceof Error ? error.message : "Failed to unmount folder.";
  } finally {
    unmountingProject.value = false;
  }
}

async function deleteCurrentProject() {
  const project = current.value;
  if (!project || project.mounted || deletingProject.value) return;

  const confirmed = await confirmDialog(
    `Delete project "${project.name}" and all of its files? This cannot be undone.`,
    { title: "Delete project", confirmLabel: "Delete", destructive: true },
  );
  if (!confirmed) return;

  projectError.value = "";
  deletingProject.value = true;
  try {
    await store.deleteProject(project.id);
    cwd.value = ".";
    selectedFile.value = "";
    editorContent.value = "";
    editorDirty.value = false;
  } catch (error) {
    projectError.value =
      error instanceof Error ? error.message : "Failed to delete project.";
  } finally {
    deletingProject.value = false;
  }
}

function cancelCreateProject() {
  creatingProject.value = false;
  newProjectName.value = "";
}

async function createProject() {
  const name = newProjectName.value.trim();
  if (!name) return;
  await store.create(name);
  newProjectName.value = "";
  creatingProject.value = false;
  cwd.value = ".";
  await store.ensureTree(".");
}

function openFile(path: string) {
  selectedFile.value = path;
}

async function loadEditorFile(path: string) {
  editorError.value = "";
  editorDirty.value = false;
  editorContent.value = "";
  if (!path || !isTextFilePath(path)) return;
  editorLoading.value = true;
  try {
    editorContent.value = await store.readTextFile(path);
  } catch (e) {
    console.error(e);
    editorError.value = "Failed to load file.";
  } finally {
    editorLoading.value = false;
  }
}

function onEditorKeydown(event: KeyboardEvent) {
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "s") {
    event.preventDefault();
    if (editorDirty.value && !editorSaving.value && !editorLoading.value) {
      void saveEditor();
    }
  }
}

async function saveEditor() {
  if (!selectedFile.value || !isTextFilePath(selectedFile.value)) return;
  editorSaving.value = true;
  editorError.value = "";
  try {
    await store.writeTextFile(selectedFile.value, editorContent.value);
    editorDirty.value = false;
  } catch (e) {
    console.error(e);
    editorError.value = "Failed to save file.";
  } finally {
    editorSaving.value = false;
  }
}

watch(
  () => store.currentProjectId,
  () => {
    cwd.value = ".";
    selectedFile.value = "";
    editorContent.value = "";
    editorDirty.value = false;
    editorError.value = "";
    void store.ensureTree(".", { force: true });
  },
);

watch(
  () => selectedFile.value,
  (path) => {
    if (!path) explorerOpen.value = true;
    previewMode.value = "raw";
    void loadEditorFile(path);
  },
);

function rebasePath(current: string, from: string, to: string) {
  if (!current || current === ".") return current;
  if (current === from) return to;
  if (current.startsWith(`${from}/`)) {
    const suffix = current.slice(from.length + 1);
    return suffix ? `${to}/${suffix}` : to;
  }
  return current;
}

function onMoved(payload: { from: string; to: string }) {
  const nextSelected = rebasePath(selectedFile.value, payload.from, payload.to);
  if (nextSelected !== selectedFile.value) {
    selectedFile.value = nextSelected;
  }
  const nextCwd = rebasePath(cwd.value, payload.from, payload.to);
  if (nextCwd !== cwd.value) {
    cwd.value = nextCwd;
  }
  // Ensure current directory reflects latest tree after a move.
  void store.ensureTree(cwd.value);
}

function setPaneWidth(percent: number) {
  leftPaneWidth.value = Math.min(70, Math.max(25, percent));
}

function updatePaneWidth(clientX: number) {
  const container = splitPaneRef.value;
  if (!container) return;
  const bounds = container.getBoundingClientRect();
  if (!bounds.width) return;
  const nextPercent = ((clientX - bounds.left) / bounds.width) * 100;
  setPaneWidth(nextPercent);
}

function onPaneResize(event: PointerEvent) {
  updatePaneWidth(event.clientX);
}

function stopPaneResize() {
  if (!isResizingPanes.value) return;
  isResizingPanes.value = false;
  window.removeEventListener("pointermove", onPaneResize);
  window.removeEventListener("pointerup", stopPaneResize);
  window.removeEventListener("pointercancel", stopPaneResize);
  document.body.classList.remove("projects-resizing");
}

function startPaneResize(event: PointerEvent) {
  if (event.button !== 0) return;
  isResizingPanes.value = true;
  updatePaneWidth(event.clientX);
  window.addEventListener("pointermove", onPaneResize);
  window.addEventListener("pointerup", stopPaneResize);
  window.addEventListener("pointercancel", stopPaneResize);
  document.body.classList.add("projects-resizing");
}
</script>

<template>
  <section
    class="native-view relative flex h-full min-h-0 flex-col gap-3 overflow-hidden"
    :class="{ 'project-folder-drop-target': isDesktop }"
    :data-file-drop-target="isDesktop ? '' : undefined"
  >
    <div
      v-if="isDesktop"
      class="project-folder-drop-overlay pointer-events-none absolute inset-3 z-50 flex items-center justify-center rounded-xl border-2 border-dashed border-accent bg-background/90 opacity-0 shadow-2 backdrop-blur-sm"
      :class="{
        'project-folder-drop-overlay-busy': mountingDroppedProject,
      }"
      aria-hidden="true"
    >
      <div class="flex flex-col items-center gap-3 text-center">
        <div
          class="flex h-14 w-14 items-center justify-center rounded-xl border border-accent/50 bg-accent/10 text-accent"
        >
          <svg
            class="h-7 w-7"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.7"
            stroke-linecap="round"
            stroke-linejoin="round"
          >
            <path
              d="M3 7a1 1 0 0 1 1-1h5l2 2h8a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1z"
            />
            <path d="M12 16v-5M9.5 13.5 12 11l2.5 2.5" />
          </svg>
        </div>
        <div>
          <p class="text-sm font-semibold text-foreground">
            {{
              mountingDroppedProject
                ? "Mounting folder…"
                : "Drop folder to mount"
            }}
          </p>
          <p class="mt-1 text-xs text-subtle-foreground">
            The folder stays in its current location on your computer.
          </p>
        </div>
      </div>
    </div>
    <Panel flat :padded="false" class="shrink-0">
      <div class="workspace-toolbar">
        <!-- Project cluster: switch · create · act -->
        <div class="flex min-w-0 flex-wrap items-center gap-2">
          <AppButton
            v-if="store.currentProjectId"
            size="sm"
            :aria-expanded="explorerOpen"
            aria-controls="project-explorer"
            @click="explorerOpen = !explorerOpen"
            >Files</AppButton
          >
          <DropdownSelect
            id="project-select"
            v-model="selectedProjectId"
            :options="projectOptions"
            class="w-56 max-w-full"
            placeholder="No mounted folders"
            size="sm"
            aria-label="Project"
            title="Current project"
          />

          <!-- New project (progressive disclosure) -->
          <AppButton
            v-if="!creatingProject"
            variant="neutral"
            size="sm"
            title="Create a new project"
            @click="startCreateProject"
          >
            <svg
              class="h-4 w-4"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2.2"
              stroke-linecap="round"
              aria-hidden="true"
            >
              <path d="M12 5v14M5 12h14" />
            </svg>
            {{ isDesktop ? "Mount folder" : "New project" }}
          </AppButton>
          <template v-else>
            <label class="sr-only" for="new-project">New project name</label>
            <input
              id="new-project"
              ref="newProjectInput"
              v-model="newProjectName"
              placeholder="Project name…"
              :class="[fieldClass, 'h-9 w-48']"
              @keydown.enter="createProject"
              @keydown.esc="cancelCreateProject"
            />
            <AppButton
              variant="accent"
              size="sm"
              :disabled="!newProjectName.trim()"
              title="Create project"
              aria-label="Create project"
              @click="createProject"
            >
              <svg
                class="h-4 w-4"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2.4"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path d="M5 12l4.5 4.5L19 7" />
              </svg>
            </AppButton>
            <AppButton
              variant="ghost"
              size="sm"
              title="Cancel"
              aria-label="Cancel new project"
              @click="cancelCreateProject"
            >
              <svg
                class="h-4 w-4"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                aria-hidden="true"
              >
                <path d="M18 6 6 18M6 6l12 12" />
              </svg>
            </AppButton>
          </template>
        </div>

        <span
          v-if="projectError"
          class="max-w-64 truncate text-xs text-danger"
          :title="projectError"
          >{{ projectError }}</span
        >

        <span v-if="store.preferenceError" role="alert" class="text-xs text-danger">
          {{ store.preferenceError }}
          <button type="button" class="underline" @click="store.setCurrent(store.currentProjectId)">
            Save current selection
          </button>
        </span>

        <!-- Project meta (far right) -->
        <div
          v-if="current"
          class="ml-auto flex flex-wrap items-center gap-2 text-xs text-subtle-foreground"
        >
          <span
            >Created
            {{ new Date(current.createdAt).toLocaleDateString() }}</span
          >
          <AppButton size="xs" :pressed="changesOpen" @click="changesOpen=!changesOpen">{{ changesOpen ? "Files" : "Changes" }}</AppButton>
          <Pill v-if="current.mounted" tone="neutral" size="sm">Mounted</Pill>
          <AppButton
            v-if="isDesktop && current.mounted"
            variant="ghost"
            size="xs"
            :loading="unmountingProject"
            :aria-label="`Unmount ${current.name}`"
            title="Remove this folder from Manifold without deleting its files"
            @click="unmountCurrentProject"
          >
            Unmount
          </AppButton>
          <AppButton
            v-else-if="!current.mounted"
            variant="ghost"
            size="xs"
            class="text-danger hover:text-danger"
            :loading="deletingProject"
            :aria-label="`Delete ${current.name}`"
            title="Permanently delete this Manifold-managed project and its files"
            @click="deleteCurrentProject"
          >
            Delete
          </AppButton>
          <Pill v-if="current.usageLoaded" tone="neutral" size="sm"
            >{{ current.files }} files</Pill
          >
          <Pill v-if="current.usageLoaded" tone="neutral" size="sm"
            >{{ (current.sizeBytes / 1024).toFixed(1) }} KB</Pill
          >
        </div>
      </div>
    </Panel>

    <ProjectChanges v-if="current && changesOpen" :key="current.id" :project="current.id" :root="current.rootPath" :dirty="editorDirty ? selectedFile : ''"
      @changed="path => { if (selectedFile === path) loadEditorFile(path) }" />
    <div
      v-else-if="store.currentProjectId"
      ref="splitPaneRef"
      class="flex min-h-0 flex-1 flex-row items-stretch gap-0 overflow-hidden"
    >
      <GlassCard
        flat
        v-show="explorerOpen"
        id="project-explorer"
        :padded="false"
        class="flex h-full min-h-0 min-w-0 shrink-0 flex-col px-1"
        :style="leftPaneStyle"
      >
        <div class="mb-3 flex flex-wrap items-center gap-1">
          <AppButton
            variant="ghost"
            size="sm"
            title="Go to project root"
            aria-label="Go to project root"
            @click="() => openDir('.')"
          >
            <svg
              class="h-4 w-4"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="1.8"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <path d="M3 11.5 12 4l9 7.5" />
              <path d="M5 10v9a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-9" />
            </svg>
          </AppButton>
          <AppButton
            v-if="cwd !== '.'"
            variant="ghost"
            size="xs"
            title="Parent folder"
            aria-label="Parent folder"
            @click="openDir(parentFolder)"
            >↑</AppButton
          >
          <div
            class="min-w-0 flex-1 truncate text-xs font-medium text-subtle-foreground"
            :title="cwd"
          >
            {{ cwd === "." ? "Files" : cwd }}
          </div>

          <div class="flex items-center gap-2">
            <!-- Selection actions (contextual) -->
            <template v-if="canDeleteSelectedItems">
              <span class="whitespace-nowrap text-xs text-subtle-foreground"
                >{{ selectedCount }} selected</span
              >
              <AppButton
                variant="danger"
                size="sm"
                title="Delete selected"
                aria-label="Delete selected"
                @click="bulkDelete"
              >
                <SolarTrashIcon class="h-4 w-4" />
              </AppButton>
              <div class="mx-1 h-5 w-px bg-border"></div>
            </template>

            <!-- Create directly in the mounted folder -->
            <AppButton
              variant="neutral"
              size="sm"
              title="New folder"
              aria-label="New folder"
              @click="mkdir"
            >
              <svg
                class="h-4 w-4"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path
                  d="M3 7a1 1 0 0 1 1-1h5l2 2h8a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1z"
                />
                <path d="M12 11v5M9.5 13.5h5" />
              </svg>
            </AppButton>
            <AppButton
              variant="neutral"
              size="sm"
              title="New file"
              aria-label="New file"
              @click="createFile"
            >
              <svg
                class="h-4 w-4"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path
                  d="M14 4H7a1 1 0 0 0-1 1v14a1 1 0 0 0 1 1h10a1 1 0 0 0 1-1V8z"
                />
                <path d="M14 4v4h4" />
                <path d="M12 12v5M9.5 14.5h5" />
              </svg>
            </AppButton>
          </div>
        </div>
        <div class="scrollbar-inset min-h-0 flex-1 overflow-auto">
          <FileTree
            class="h-full"
            ref="treeRef"
            :selected="selectedFile"
            :root-path="cwd"
            @select="openFile"
            @open-dir="openDir"
            @moved="onMoved"
          />
        </div>
      </GlassCard>

      <div
        v-show="explorerOpen"
        class="flex w-4 shrink-0 self-stretch items-stretch justify-center"
      >
        <button
          type="button"
          class="projects-splitter halo-focus"
          role="separator"
          aria-orientation="vertical"
          aria-controls="project-explorer"
          :aria-valuemin="25"
          :aria-valuemax="70"
          :aria-valuenow="Math.round(leftPaneWidth)"
          @keydown.left.prevent="setPaneWidth(leftPaneWidth - 3)"
          @keydown.right.prevent="setPaneWidth(leftPaneWidth + 3)"
          :class="{ 'projects-splitter-active': isResizingPanes }"
          aria-label="Resize file tree and preview panes"
          title="Drag or use the arrow keys to resize"
          @pointerdown.prevent="startPaneResize"
        >
          <span class="projects-splitter-handle"></span>
        </button>
      </div>

      <GlassCard
        flat
        :padded="false"
        class="flex h-full min-h-0 min-w-0 flex-1 flex-col px-1"
      >
        <div
          class="mb-3 flex min-h-8 flex-wrap items-center justify-between gap-2"
        >
          <div class="flex min-w-0 flex-1 items-center gap-2">
            <svg
              class="h-4 w-4 shrink-0 text-faint-foreground"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="1.7"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <path
                d="M14 3H7a1 1 0 0 0-1 1v16a1 1 0 0 0 1 1h10a1 1 0 0 0 1-1V7z"
              />
              <path d="M14 3v4h4" />
            </svg>
            <span
              class="truncate text-sm font-medium text-foreground"
              :title="selectedFile"
              >{{ selectedFile || "Preview" }}</span
            >
            <span v-if="editorError" class="shrink-0 text-xs text-danger">{{
              editorError
            }}</span>
            <span
              v-else-if="editorLoading"
              class="shrink-0 text-xs text-subtle-foreground"
              >Loading…</span
            >
            <span v-else-if="editorDirty" class="shrink-0 text-xs text-warning"
              >• Unsaved</span
            >
          </div>
          <div class="flex shrink-0 items-center gap-2">
            <MSegmented
              v-if="isMarkdownFile"
              v-model="previewMode"
              :options="[
                { value: 'raw', label: 'Raw' },
                { value: 'markdown', label: 'Markdown' },
              ]"
            />
            <AppButton
              v-if="isTextFile"
              variant="accent"
              size="sm"
              :loading="editorSaving"
              :disabled="editorLoading || editorSaving || !editorDirty"
              title="Save (⌘S)"
              aria-label="Save file"
              @click="saveEditor"
            >
              <svg
                class="h-4 w-4"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path
                  d="M5 4h11l3 3v13a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1z"
                />
                <path d="M8 4v5h7" />
                <path d="M8 21v-6h8v6" />
              </svg>
            </AppButton>
          </div>
        </div>
        <div class="scrollbar-inset min-h-0 flex-1 overflow-auto">
          <div
            v-if="!selectedFile"
            class="flex h-full flex-col items-center justify-center gap-2 rounded-lg border border-border bg-surface/40 p-4 text-center text-sm text-subtle-foreground"
          >
            <h2
              class="max-w-full truncate text-base font-semibold text-foreground"
            >
              File preview
            </h2>
            <span>Select a file to preview or edit it.</span>
            <AppButton
              v-if="!explorerOpen"
              size="sm"
              @click="explorerOpen = true"
              >Show files</AppButton
            >
          </div>
          <template v-else>
            <div v-if="isTextFile" class="flex h-full flex-col">
              <textarea
                v-if="!isMarkdownFile || previewMode === 'raw'"
                v-model="editorContent"
                :aria-label="`Edit ${selectedFile}`"
                class="min-h-[360px] flex-1 resize-none rounded-md border border-border bg-surface p-4 font-mono text-[13px] leading-6 text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                spellcheck="false"
                @input="editorDirty = true"
                @keydown="onEditorKeydown"
              />
              <div
                v-else
                class="project-markdown-surface min-h-[360px] flex-1 rounded-md border border-border bg-surface shadow-inner"
              >
                <MarkdownPreview :source="editorContent" />
              </div>
            </div>
            <div v-else-if="/\.(png|jpe?g|gif|svg|webp)$/i.test(selectedFile)">
              <img
                :src="previewUrl"
                alt="preview"
                class="max-w-full rounded-md border border-border"
              />
            </div>
            <div v-else class="text-sm text-subtle-foreground">
              Preview not available.
              <a
                :href="previewUrl"
                target="_blank"
                class="text-accent hover:underline"
                >Open</a
              >
            </div>
          </template>
        </div>
      </GlassCard>
    </div>

    <div
      v-else
      class="flex min-h-0 flex-1 flex-col items-center justify-center gap-4 text-center"
    >
      <div
        class="flex h-14 w-14 items-center justify-center rounded-xl border border-[rgb(var(--line-strong))] bg-surface-muted text-accent"
      >
        <svg
          class="h-7 w-7"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.5"
          stroke-linecap="round"
          stroke-linejoin="round"
          aria-hidden="true"
        >
          <path
            d="M3 7a1 1 0 0 1 1-1h5l2 2h8a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1z"
          />
        </svg>
      </div>
      <div>
        <p class="text-lg font-semibold">No project selected</p>
        <p class="mx-auto mt-1 max-w-sm text-sm text-subtle-foreground">
          {{
            isDesktop
              ? "Mount a host folder to give Manifold a real workspace. Its files stay in their original location."
              : "Projects are isolated workspaces where agents read and write files. Pick one from the selector, or name a new one and create it."
          }}
        </p>
      </div>
      <AppButton variant="accent" size="sm" @click="startCreateProject">{{
        isDesktop ? "Mount folder" : "New project"
      }}</AppButton>
    </div>
  </section>
</template>

<style scoped>
.project-folder-drop-overlay {
  visibility: hidden;
  transition:
    opacity 120ms ease,
    visibility 120ms ease;
}

.project-folder-drop-target.file-drop-target-active
  > .project-folder-drop-overlay,
.project-folder-drop-overlay-busy {
  visibility: visible;
  opacity: 1;
}

.project-markdown-surface {
  overflow: hidden;
}

.projects-splitter {
  position: relative;
  display: block;
  height: 100%;
  width: 100%;
  padding: 0;
  border: 0;
  appearance: none;
  cursor: col-resize;
  background: transparent;
}

.projects-splitter::before {
  content: "";
  position: absolute;
  top: 0.75rem;
  bottom: 0.75rem;
  left: 50%;
  width: 1px;
  transform: translateX(-50%);
  background: rgb(var(--color-border));
  transition: background-color 150ms ease;
}

.projects-splitter:hover::before,
.projects-splitter-active::before {
  background: rgb(var(--color-accent));
}

.projects-splitter-handle {
  position: absolute;
  top: 50%;
  left: 50%;
  height: 3.5rem;
  width: 0.4rem;
  transform: translate(-50%, -50%);
  border-radius: 9999px;
  background: rgb(var(--color-surface-muted));
  border: 1px solid rgb(var(--color-border));
}

:global(body.projects-resizing) {
  cursor: col-resize;
  user-select: none;
}
</style>
