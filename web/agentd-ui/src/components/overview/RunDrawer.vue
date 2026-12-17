<template>
  <dialog
    ref="dialog"
    class="ml-auto mr-0 h-full max-h-full w-full max-w-[540px] overflow-y-auto bg-surface p-5 text-foreground shadow-xl backdrop:bg-black/40"
    aria-labelledby="inspect-title"
    @close="close"
  >
    <header class="flex items-center justify-between">
      <h2 id="inspect-title" class="text-lg font-semibold">Run details</h2>
      <button
        type="button"
        class="halo-focus rounded border border-border px-3 py-1"
        @click="dialog?.close()"
      >
        Close
      </button>
    </header>
    <p v-if="looking" role="status" class="mt-3 text-sm">Finding run…</p>
    <RunInspector
      v-else-if="selected"
      :key="selected.event_id + (focus ?? '')"
      :run="selected"
      :range="range"
      :focus="focus"
    />
  </dialog>
</template>

<script setup lang="ts">
import { ref } from "vue";
import {
  fetchEvents,
  type DiagnosticEvent,
  type HistoryWindow,
} from "@/api/diagnostics";
import RunInspector from "./RunInspector.vue";

const props = defineProps<{ range: HistoryWindow }>();
const emit = defineEmits<{ closed: [] }>();
const dialog = ref<HTMLDialogElement>();
const selected = ref<DiagnosticEvent | null>(null);
const focus = ref<string>();
const looking = ref(false);
let request: AbortController | undefined;

/**
 * Opens the run that an event belongs to. A run summary is shown directly.
 * For any other event the summary is looked up by run, and the event is
 * focused. Inspection never replays or changes a run.
 */
async function open(event: DiagnosticEvent) {
  request?.abort();
  focus.value = event.event === "run.ended" ? undefined : event.event_id;
  selected.value = event;
  dialog.value?.showModal();
  if (event.event === "run.ended" || !event.run_id) return;
  const controller = new AbortController();
  request = controller;
  looking.value = true;
  try {
    const page = await fetchEvents(
      props.range,
      { run: event.run_id, kind: "run.ended", limit: 1 },
      controller.signal,
    );
    if (request === controller && page.events[0])
      selected.value = page.events[0];
  } catch {
    // Keep the event itself. The inspector reports the run as not ended.
  } finally {
    if (request === controller) looking.value = false;
  }
}
function close() {
  request?.abort();
  looking.value = false;
  selected.value = null;
  emit("closed");
}
defineExpose({ open, close: () => dialog.value?.close() });
</script>
