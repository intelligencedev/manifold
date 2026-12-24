<script setup lang="ts">
import { computed, ref } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { listFileChanges } from "@/api/runs";
import {
  byPath,
  changeWords,
  canPutBack,
  diffLines,
  putBack,
  type ChangedPath,
} from "@/lib/files/changes";
import { useProjectsStore } from "@/stores/projects";
import { confirmDialog } from "@/composables/dialogs";
import AppButton from "@/components/ui/AppButton.vue";
const props = defineProps<{ project: string; root?: string; dirty: string }>();
const emit = defineEmits<{ changed: [path: string] }>();
const store = useProjectsStore();
const { data, isError, isPending, refetch } = useQuery({
  queryKey: ["file-changes", props.project],
  queryFn: () => listFileChanges(props.project),
});
const files = computed(() => byPath(data.value ?? [], props.root));
const busy = ref(false);
const notice = ref("");
const undone = ref(new Set<string>());
const key = (file: ChangedPath) =>
  JSON.stringify([file.runId, file.path, file.at]);
async function undo(file: ChangedPath) {
  if (busy.value || props.project !== store.currentProjectId) return;
  busy.value = true;
  notice.value = "";
  try {
    const original = await store.readTextFile(file.path);
    const before = putBack(original, file);
    if (!before) {
      notice.value = "The recorded edits no longer match this file.";
      return;
    }
    const remove = before === "delete";
    if (
      !(await confirmDialog(
        remove
          ? "Delete the file added by this run?"
          : "Reverse the recorded edits in this file?",
        {
          title: file.path,
          destructive: true,
          confirmLabel: remove ? "Delete file" : "Undo edits",
        },
      ))
    )
      return;
    if (
      props.project !== store.currentProjectId ||
      props.dirty === file.path ||
      (await store.readTextFile(file.path)) !== original ||
      props.project !== store.currentProjectId
    ) {
      notice.value =
        "The project or file changed. Refresh before trying again.";
      return;
    }
    if (before === "delete") await store.removePath(file.path);
    else await store.writeTextFile(file.path, before.text);
    undone.value.add(key(file));
    notice.value = "Undid changes to " + file.path;
    emit("changed", file.path);
  } catch {
    notice.value = "Could not undo this change. Check the file and refresh.";
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section class="min-h-0 flex-1 overflow-auto p-3 text-sm">
    <AppButton size="xs" class="float-right" @click="refetch()"
      >Refresh</AppButton
    >
    <h2 class="mb-3 font-semibold">Latest agent changes by file</h2>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="isError" role="alert">Could not read changes.</p>
    <p v-else-if="!files.length">
      {{ isPending ? "Loading changes…" : "No recorded file changes." }}
    </p>
    <details
      v-for="file in files"
      :key="key(file)"
      class="border-b border-border py-3"
    >
      <summary class="cursor-pointer break-all">
        {{ file.path }} · {{ changeWords(file) }} ·
        {{ new Date(file.at).toLocaleString() }}
      </summary>
      <div class="my-3 flex items-center gap-3">
        <RouterLink
          class="text-accent"
          :to="{ name: 'durable', query: { run: file.runId } }"
          >Run details</RouterLink
        >
        <AppButton
          v-if="canPutBack(file)"
          :disabled="busy || dirty === file.path || undone.has(key(file))"
          size="xs"
          @click="undo(file)"
          >{{ undone.has(key(file)) ? "Undone" : "Undo…" }}</AppButton
        >
      </div>
      <div v-for="(step, i) in file.steps" :key="i">
        <p v-if="!step.edits?.length" class="text-muted-foreground">
          No recorded text diff.
        </p>
        <pre
          v-for="(edit, j) in step.edits"
          :key="j"
          class="mb-2 overflow-auto rounded bg-surface-muted p-2 text-xs"
        ><span v-for="(line,k) in diffLines(edit)" :key="k" class="block" :class="{'text-danger':line.kind==='gone','text-success':line.kind==='new'}">{{line.kind==='gone'?'− ':line.kind==='new'?'+ ':'  '}}{{line.text}}</span></pre>
      </div>
    </details>
  </section>
</template>
