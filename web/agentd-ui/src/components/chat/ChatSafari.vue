<template>
  <div v-if="state || error">
    <button
      class="rounded border border-border px-2 py-1 text-xs"
      :disabled="disabled || busy"
      @click="show"
    >
      {{ state?.active ? "Safari counts active" : "Safari counts" }}
    </button>
    <dialog
      ref="panel"
      aria-labelledby="safari-heading"
      class="m-auto max-w-sm rounded border border-border bg-surface p-4 text-foreground"
      @close="code = ''"
    >
      <h2 id="safari-heading" class="font-semibold">Share Safari counts</h2>
      <p class="my-2 text-sm">
        Only the orchestrator in this chat and project can request normal tab
        and window counts. Access ends after one run, five minutes, or 16
        requests. No titles, URLs or page content.
      </p>
      <p v-if="error" role="alert">{{ error }}</p>
      <form v-if="state && !state.active" @submit.prevent="request('POST')">
        <label class="text-sm"
          >Choose Share counts in the paired ManifoldProbe app. Enter the code
          here, never in a message.
          <input
            v-model="code"
            type="password"
            inputmode="numeric"
            autocomplete="off"
            required
            pattern="[0-9]{8}"
            maxlength="8"
            class="my-2 w-full rounded border border-border bg-surface p-2"
        /></label>
        <button
          class="rounded border border-border px-2 py-1"
          :disabled="busy || disabled || code.length !== 8"
        >
          Allow this run
        </button>
      </form>
      <button
        v-if="state?.active"
        :disabled="busy"
        class="rounded border border-border px-2 py-1"
        @click="request('DELETE')"
      >
        Stop sharing
      </button>
      <button class="mt-2 block text-sm" @click="panel?.close()">Close</button>
    </dialog>
  </div>
</template>
<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from "vue";
import { apiClient } from "@/api/clientCore";
const props = defineProps<{ chat: string; disabled: boolean }>();
const panel = ref<HTMLDialogElement>();
const state = ref<{ active: boolean; project: string }>();
const busy = ref(false),
  code = ref(""),
  error = ref("");
let timer: ReturnType<typeof setTimeout> | undefined;
let disposed = false;
function show() {
  error.value = "";
  code.value = "";
  panel.value?.showModal();
  void request("GET");
}
async function request(method: "GET" | "POST" | "DELETE") {
  if (busy.value || disposed) return;
  clearTimeout(timer);
  busy.value = true;
  const data =
    method === "POST"
      ? { project: state.value?.project, code: code.value }
      : undefined;
  if (method !== "GET") code.value = "";
  try {
    const response = await apiClient.request<{
      active: boolean;
      project: string;
    }>({
      url: "/browser/safari/session",
      method,
      params: { session_id: props.chat },
      data,
      headers: { "X-Manifold-Browser": "1" },
    });
    if (disposed) return;
    if (method === "DELETE" && state.value) state.value.active = false;
    else state.value = response.status === 204 ? undefined : response.data;
    if (method !== "GET") {
      error.value = "";
      panel.value?.close();
    }
  } catch {
    if (method !== "GET" || state.value)
      error.value =
        "Could not confirm Safari permission. Check the companion and try again.";
  } finally {
    busy.value = false;
    if (!disposed && state.value?.active)
      timer = setTimeout(() => request("GET"), 4000);
  }
}
onMounted(() => request("GET"));
watch(
  () => props.disabled,
  (saving) => {
    code.value = "";
    panel.value?.close();
    if (!saving) void request("GET");
  },
);
onUnmounted(() => {
  disposed = true;
  clearTimeout(timer);
});
</script>
