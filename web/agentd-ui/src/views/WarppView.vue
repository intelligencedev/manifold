<template>
  <div class="native-view warpp-view">
    <header class="warpp-view__toolbar">
      <select
        :disabled="busy"
        aria-label="Workflow"
        :value="editor.doc?.id ?? ''"
        @change="onSelectWorkflow($event)"
      >
        <option value="">— workflow —</option>
        <option v-for="w in editor.workflows" :key="w.id" :value="w.id">
          {{ w.name || w.id }}
        </option>
      </select>
      <input
        v-model="newId"
        aria-label="New workflow ID"
        class="warpp-view__newid"
        placeholder="new-workflow-id"
      />
      <button :disabled="busy" @click="onNew">New</button>
      <template v-if="desktop">
        <button :disabled="busy" @click="transfer(false)">
          Import template
        </button>
        <button
          :disabled="busy || !editor.doc?.nodes.length"
          @click="transfer(true)"
        >
          Export template
        </button>
      </template>
      <button :disabled="busy || !editor.doc" @click="onSave">Save</button>
      <button :disabled="busy || !editor.doc" @click="onValidate">
        Validate
      </button>
      <button
        :disabled="busy || !editor.doc || run.busy || editor.dirty"
        @click="showRun = true"
      >
        Run
      </button>
      <button
        :aria-expanded="showTimeline"
        @click="showTimeline = !showTimeline"
      >
        Timeline
      </button>
      <button
        class="warpp-view__danger"
        :disabled="busy || !editor.doc || editor.dirty || run.busy"
        title="Delete this workflow"
        @click="openDeleteConfirm"
      >
        Delete
      </button>
      <div class="ml-auto flex gap-1">
        <button
          :aria-expanded="catalogOpen"
          @click="catalogOpen = !catalogOpen"
        >
          Catalog
        </button>
        <button
          :aria-expanded="inspectorOpen"
          @click="inspectorOpen = !inspectorOpen"
        >
          Inspector
        </button>
      </div>
      <span v-if="editor.dirty" class="warpp-view__dirty">● unsaved</span>
    </header>
    <p v-if="error" class="px-3 py-2 text-sm text-danger" role="alert">
      {{ error }}
    </p>
    <p v-else-if="notice" class="px-3 py-2 text-sm" role="status">
      {{ notice }}
    </p>

    <div v-if="editor.diagnostics.length" class="warpp-view__diags">
      <div
        v-for="(d, i) in editor.diagnostics"
        :key="i"
        class="warpp-view__diag"
        :class="'is-' + d.severity"
      >
        <strong>{{ d.code }}</strong> {{ d.message }}
      </div>
    </div>

    <div class="warpp-view__body">
      <aside
        v-show="catalogOpen"
        aria-label="Node catalog"
        class="warpp-view__catalog"
      >
        <CatalogPanel @add="onAdd" />
      </aside>
      <main class="warpp-view__canvas">
        <CanvasPane v-if="editor.doc" />
        <div v-else class="warpp-view__placeholder">
          Create or open a workflow to begin.
        </div>
      </main>
      <aside
        v-show="inspectorOpen"
        aria-label="Node inspector"
        class="warpp-view__inspector"
      >
        <InspectorPanel />
      </aside>
    </div>

    <div v-if="showTimeline" class="warpp-view__drawer">
      <RunTimeline />
    </div>

    <dialog
      v-if="showRun"
      v-modal
      aria-label="Run inputs"
      class="warpp-view__modal"
      @cancel.prevent="showRun = false"
      @click.self="showRun = false"
    >
      <div class="warpp-view__dialog">
        <div class="warpp-view__dialog-title">Run inputs</div>
        <div
          v-for="p in runInputs"
          :key="p.name"
          class="warpp-view__dialog-field"
        >
          <label
            >{{ p.name }} <span>{{ p.type }}</span></label
          >
          <input :aria-label="p.name" v-model="runValues[p.name]" />
        </div>
        <div class="warpp-view__dialog-actions">
          <button @click="showRun = false">Cancel</button>
          <button :disabled="run.busy || editor.dirty" @click="onRun">
            Start run
          </button>
        </div>
      </div>
    </dialog>

    <dialog
      v-modal
      aria-label="Delete workflow"
      @cancel.prevent="closeDeleteConfirm"
      v-if="showDeleteConfirm"
      class="warpp-view__modal"
      @click.self="closeDeleteConfirm"
    >
      <div class="warpp-view__dialog">
        <div class="warpp-view__dialog-title">Delete workflow</div>
        <p class="warpp-view__dialog-text">
          Permanently delete
          <strong>{{ editor.doc?.name || editor.doc?.id }}</strong
          >? This cannot be undone.
        </p>
        <p v-if="deleteError" class="warpp-view__dialog-error">
          {{ deleteError }}
        </p>
        <div class="warpp-view__dialog-actions">
          <button :disabled="deletePending" @click="closeDeleteConfirm">
            Cancel
          </button>
          <button
            class="warpp-view__danger"
            :disabled="deletePending"
            @click="onDelete"
          >
            {{ deletePending ? "Deleting…" : "Delete" }}
          </button>
        </div>
      </div>
    </dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue";
import CatalogPanel from "@/components/warpp/CatalogPanel.vue";
import CanvasPane from "@/components/warpp/CanvasPane.vue";
import InspectorPanel from "@/components/warpp/InspectorPanel.vue";
import RunTimeline from "@/components/warpp/RunTimeline.vue";
import { useWarppEditor } from "@/stores/warppEditor";
import { FlowTemplates, isDesktop } from "@/lib/native";
import { confirmDialog } from "@/composables/dialogs";
import { useWarppRun } from "@/stores/warppRun";

const vModal = { mounted: (element: HTMLDialogElement) => element.showModal() };
const editor = useWarppEditor();
const run = useWarppRun();

const desktop = isDesktop();
const error = ref("");
const notice = ref("");
const busy = ref(false);

async function edit(action: () => Promise<void>, failure: string) {
  if (busy.value) return;
  busy.value = true;
  notice.value = error.value = "";
  try {
    await action();
  } catch {
    error.value = failure;
  } finally {
    busy.value = false;
  }
}
async function discard() {
  return (
    !editor.dirty ||
    (await confirmDialog("Unsaved changes will be lost.", {
      title: "Discard this draft?",
      confirmLabel: "Discard",
      destructive: true,
    }))
  );
}
async function transfer(exporting: boolean) {
  await edit(
    async () => {
      if (exporting) {
        if (
          !editor.doc ||
          !(await confirmDialog(
            "Only node and input identifiers, types, connections and positions are included. Check names for sensitive information. Literal values, notes, project links and publication settings are omitted.",
            {
              title: "Export a reusable graph?",
              confirmLabel: "Save template",
            },
          ))
        )
          return;
        const saved = await FlowTemplates.Export(
          JSON.stringify({
            version: 1,
            document: editor.doc,
            canvas: editor.canvas,
          }),
        );
        if (saved) notice.value = "Flow template saved.";
        return;
      }
      const raw = await FlowTemplates.Import();
      if (!raw || !(await discard())) return;
      editor.importTemplate(raw);
      notice.value =
        "Review this new draft and fill in missing values before saving. Tools are unpublished.";
    },
    exporting
      ? "Could not export. Choose a new JSON file for a template up to 1 MiB."
      : "Could not open this template. Choose a valid Flow JSON file up to 1 MiB.",
  );
}

const catalogOpen = ref(true);
const inspectorOpen = ref(true);
const newId = ref("");
const showRun = ref(false);
const showTimeline = ref(false);
const showDeleteConfirm = ref(false);
const deletePending = ref(false);
const deleteError = ref("");
const runValues = reactive<Record<string, string>>({});

watch(
  () => editor.doc?.id,
  () => {
    showRun.value = false;
    for (const name of Object.keys(runValues)) delete runValues[name];
  },
);

const runInputs = computed(() => editor.doc?.inputs ?? []);

onMounted(() =>
  edit(async () => {
    await editor.loadCatalog();
    await editor.loadList();
  }, "Could not load the workflow catalog. Reopen Flow to retry."),
);

async function onSelectWorkflow(e: Event): Promise<void> {
  const picker = e.target as HTMLSelectElement;
  const id = picker.value;
  await edit(async () => {
    if (id && (await discard())) await editor.load(id);
  }, "Could not open this workflow. Try again.");
  picker.value = editor.doc?.id ?? "";
}

async function onNew() {
  const id = newId.value.trim();
  await edit(async () => {
    if (
      !/^[a-zA-Z0-9_-]+$/.test(id) ||
      editor.workflows.some((w) => w.id === id)
    ) {
      error.value =
        "Choose a new workflow ID using letters, numbers, hyphens or underscores.";
      return;
    }
    if (!(await discard())) return;
    editor.create(id, id);
    newId.value = "";
  }, "Could not create this draft.");
}

function onAdd(type: string): void {
  const parent =
    editor.selectedPath &&
    editor.nodeAtPath(editor.selectedPath)?.type === "control.map"
      ? editor.selectedPath
      : undefined;
  editor.addNode(type, { x: 120, y: 120 }, parent);
}

async function onSave(): Promise<void> {
  await edit(async () => {
    if (await editor.save()) {
      notice.value = "Workflow saved.";
      await editor.loadList();
    }
  }, "Could not save or refresh the workflow list. Check the draft and retry.");
}

async function onValidate() {
  await edit(async () => {
    await editor.runValidate();
    if (!editor.diagnostics.length) notice.value = "Workflow validated.";
  }, "Could not validate this workflow. Check the draft and retry.");
}

function onRun(): void {
  if (busy.value || !editor.doc || run.busy || editor.dirty) return;
  showRun.value = false;
  showTimeline.value = true;
  const input = Object.fromEntries(
    runInputs.value
      .filter((p) => Object.hasOwn(runValues, p.name))
      .map((p) => [p.name, runValues[p.name]]),
  );
  void run.start(editor.doc.id, input);
}

function openDeleteConfirm(): void {
  if (busy.value || !editor.doc || editor.dirty || run.busy) return;
  deleteError.value = "";
  showDeleteConfirm.value = true;
}

function closeDeleteConfirm(): void {
  if (deletePending.value) return;
  showDeleteConfirm.value = false;
}

async function onDelete(): Promise<void> {
  const id = editor.doc?.id;
  if (!id || deletePending.value || editor.dirty || run.busy) return;
  deletePending.value = true;
  deleteError.value = "";
  try {
    await editor.remove(id);
    showDeleteConfirm.value = false;
  } catch {
    deleteError.value = "Failed to delete workflow.";
  }
  deletePending.value = false;
}
</script>

<style scoped>
.warpp-view {
  display: flex;
  flex-direction: column;
  height: 100%;
}
.warpp-view__toolbar {
  flex-wrap: wrap;
  font-size: 0.8125rem;
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
  padding: 8px 12px;
  border-bottom: 1px solid rgb(var(--color-border));
}
.warpp-view__toolbar select,
.warpp-view__toolbar input,
.warpp-view__toolbar button {
  padding: 5px 8px;
  border-radius: 6px;
  border: 1px solid rgb(var(--color-border));
  background: rgb(var(--color-surface));
  color: inherit;
}
.warpp-view__dirty {
  color: rgb(var(--color-warning));
}
.warpp-view__diags {
  border-bottom: 1px solid rgb(var(--color-border));
  max-height: 120px;
  overflow: auto;
}
.warpp-view__diag {
  padding: 4px 12px;
  font-size: 12px;
}
.warpp-view__diag.is-error {
  color: rgb(var(--color-danger));
}
.warpp-view__diag.is-warning {
  color: rgb(var(--color-warning));
}
.warpp-view__body {
  flex: 1;
  display: flex;
  min-height: 0;
}
.warpp-view__toolbar button[aria-expanded="true"],
.warpp-view__toolbar button:enabled:hover {
  border-color: rgb(var(--color-accent));
  background: rgb(var(--color-accent) / 0.1);
}
.warpp-view__toolbar button:disabled {
  opacity: 0.5;
}
.warpp-view__catalog {
  width: clamp(180px, 18%, 250px);
}
.warpp-view__catalog,
.warpp-view__inspector {
  border-right: 1px solid rgb(var(--color-border));
  overflow: auto;
}
.warpp-view__inspector {
  width: clamp(240px, 26%, 360px);
  border-right: none;
  border-left: 1px solid rgb(var(--color-border));
}
.warpp-view__canvas {
  flex: 1;
  min-width: 0;
  position: relative;
  min-height: 0;
}
.warpp-view__placeholder {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  opacity: 0.6;
}
.warpp-view__drawer {
  height: 200px;
  border-top: 1px solid rgb(var(--color-border));
}
.warpp-view__modal {
  color: inherit;
  background: transparent;
  padding: 0;
  border: 0;
  margin: auto;
}
.warpp-view__modal::backdrop {
  background: rgba(0, 0, 0, 0.5);
}
.warpp-view__dialog {
  background: rgb(var(--color-surface));
  border: 1px solid rgb(var(--color-border));
  border-radius: 8px;
  padding: 16px;
  min-width: 320px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.warpp-view__dialog-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.warpp-view__dialog-field input {
  padding: 5px 7px;
  border-radius: 6px;
  border: 1px solid rgb(var(--color-border));
  background: rgb(var(--color-background));
  color: inherit;
}
.warpp-view__dialog-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
.warpp-view__dialog-text {
  font-size: 13px;
  line-height: 1.4;
  opacity: 0.85;
}
.warpp-view__dialog-error {
  font-size: 12px;
  color: rgb(var(--color-danger));
}
.warpp-view__toolbar button.warpp-view__danger {
  border-color: rgb(var(--color-danger) / 0.5);
  color: rgb(var(--color-danger));
}
.warpp-view__toolbar button.warpp-view__danger:disabled {
  opacity: 0.5;
}
.warpp-view__dialog button.warpp-view__danger {
  border: 1px solid rgb(var(--color-danger) / 0.5);
  border-radius: 6px;
  background: rgb(var(--color-danger) / 0.12);
  color: rgb(var(--color-danger));
  padding: 5px 8px;
}
</style>
