<template>
  <div
    v-if="
      chrome &&
      (state?.disconnected ||
        (error && !state) ||
        (state && !state.origins?.length))
    "
  >
    <AppButton size="xs" @click="openConnection">
      {{
        error
          ? "Chrome unavailable"
          : state?.disconnected
            ? "Chrome · Connect"
            : "Chrome paused"
      }}
    </AppButton>
    <dialog
      ref="connection"
      class="m-auto max-w-md rounded border border-border bg-surface p-4 text-foreground"
      aria-label="Chrome connection"
      @close="connecting = false"
    >
      <p v-if="error" role="alert">
        Could not check Chrome access for this chat. Check the project and
        retry.
      </p>
      <ChromeConnection
        v-else-if="state?.disconnected && connecting"
        @connected="update()"
      />
      <p v-else>
        Browser access is paused or unavailable. Check Settings → Browser.
      </p>
      <div class="mt-4 flex justify-end gap-2">
        <AppButton size="sm" @click="connection?.close()">Close</AppButton>
        <AppButton size="sm" @click="update()">Check connection</AppButton>
      </div>
    </dialog>
  </div>
  <div v-else-if="state?.origins?.length">
    <AppButton size="xs" :pressed="!!state.origin" @click="show">
      {{
        state.review
          ? chrome
            ? "Review Chrome edit"
            : "Review edit"
          : state.origin
            ? chrome
              ? "Chrome active"
              : "Browser active"
            : chrome
              ? "Chrome"
              : "Browser"
      }}
    </AppButton>
    <dialog
      ref="panel"
      @close="clearPreview"
      class="m-auto max-w-sm rounded border border-border bg-surface p-4 text-foreground"
      :aria-labelledby="chrome ? 'chrome-title' : 'browser-title'"
    >
      <h2 :id="chrome ? 'chrome-title' : 'browser-title'" class="font-semibold">
        {{ chrome ? "Connected Chrome" : "Isolated browser" }}
      </h2>
      <p v-if="chrome && state.group" class="mt-2 text-sm">
        Tab group · <strong>{{ state.group }}</strong>
      </p>
      <p v-if="chrome" class="my-2 text-sm">
        <template v-if="state.origins.includes('https://*')"
          >Allow the selected specialist, orchestrator and its direct delegates
          to read signed-in pages across HTTPS websites</template
        >
        <template v-else
          >Allow the selected specialist or orchestrator to read signed-in pages
          on this site</template
        >
        across turns in this chat and project. Page text goes to the model.
        Access ends when you stop it, change projects or disconnect. Selecting a
        tab takes it back.
      </p>
      <p v-else class="my-2 text-sm">
        The orchestrator can read pages<span v-if="!state.textOnly">
          and send screenshots to the model</span
        >
        for one run, for up to ten minutes. It uses a fresh profile with no
        personal logins.
      </p>
      <p v-if="state.edits" class="mb-2 text-sm">
        Draft edits require separate approval. The site may save changes
        immediately.
      </p>
      <label
        v-if="chrome && state.origin && chromeOnly !== undefined"
        class="my-2 flex items-start gap-2 text-sm"
      >
        <input
          type="checkbox"
          :checked="chromeOnly"
          @change="emit('update:chromeOnly', !chromeOnly)"
        />
        <span
          >Use only Chrome for the next message. Read-only, without delegation
          or other tools.</span
        >
      </label>
      <p v-if="state.origin" role="status">
        {{
          state.origin === "https://*"
            ? "All HTTPS websites · read only"
            : state.origin
        }}
        · {{ state.last }}
      </p>
      <label v-else
        >Website
        <select
          v-model="origin"
          class="w-full rounded border border-border bg-surface p-2"
        >
          <option v-for="site in state.origins" :key="site" :value="site">
            {{ site === "https://*" ? "All HTTPS websites · read only" : site }}
          </option>
        </select>
      </label>
      <ol
        v-if="state.history?.length"
        aria-label="Recent actions"
        class="my-2 flex flex-wrap gap-2 text-xs"
      >
        <li v-for="(action, i) in state.history" :key="i">{{ action }}</li>
      </ol>
      <AppButton
        v-if="state.preview && !preview"
        size="xs"
        @click="loadPreview(state.preview)"
        >View capture</AppButton
      >
      <img
        v-if="preview"
        :src="preview"
        alt="Latest capture from the isolated browser"
      />
      <section
        v-if="state.review"
        class="my-3 rounded border border-border p-2"
        aria-label="Review draft edit"
      >
        <h3>Review {{ state.review.action }} on {{ state.origin }}</h3>
        <p class="break-all">
          Field <bdi>{{ state.review.label }}</bdi>
        </p>
        <p class="whitespace-pre-wrap break-all">
          Value <bdi>{{ JSON.stringify(state.review.value) }}</bdi>
        </p>
        <AppButton :disabled="busy" size="sm" @click="update('POST', false)"
          >Reject</AppButton
        >
        <AppButton
          :disabled="busy"
          size="sm"
          variant="accent"
          @click="update('POST', true)"
          >Approve this edit</AppButton
        >
      </section>
      <p v-if="error" role="alert">
        Could not confirm browser access. Refresh and try again.
      </p>
      <div class="mt-4 flex justify-end gap-2">
        <AppButton size="sm" @click="panel?.close()">Close</AppButton>
        <AppButton
          v-if="state.origin"
          size="sm"
          variant="danger"
          :loading="busy"
          @click="update('DELETE')"
          >Stop</AppButton
        >
        <AppButton
          v-else
          size="sm"
          variant="accent"
          :disabled="!origin"
          :loading="busy"
          @click="update('POST')"
          >{{ chrome ? "Allow" : "Allow once" }}</AppButton
        >
      </div>
    </dialog>
  </div>
</template>
<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import {
  browserPreview,
  browserSession,
  type BrowserStatus,
} from "@/api/browser";
import ChromeConnection from "@/components/settings/ChromeConnection.vue";
import AppButton from "@/components/ui/AppButton.vue";

const props = defineProps<{
  chat: string;
  chrome?: boolean;
  chromeOnly?: boolean;
}>();
const emit = defineEmits<{ "update:chromeOnly": [enabled: boolean] }>();
const connection = ref<HTMLDialogElement>();
const connecting = ref(false);
function openConnection() {
  connecting.value = true;
  connection.value?.showModal();
  void update();
}
const panel = ref<HTMLDialogElement>();
const state = ref<BrowserStatus>();
const origin = ref("");
const busy = ref(false);
const error = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;
const lifetime = new AbortController();
const preview = ref("");
function clearPreview() {
  if (preview.value) URL.revokeObjectURL(preview.value);
  preview.value = "";
}
async function loadPreview(id: string) {
  try {
    const data = await browserPreview(props.chat, id, lifetime.signal);
    if (
      !lifetime.signal.aborted &&
      panel.value?.open &&
      state.value?.preview === id &&
      data.type === "image/png"
    ) {
      clearPreview();
      preview.value = URL.createObjectURL(data);
    }
  } catch {
    if (!lifetime.signal.aborted) error.value = true;
  }
}
watch(() => state.value?.preview, clearPreview);
async function update(
  method: "GET" | "POST" | "DELETE" = "GET",
  accept?: boolean,
) {
  if (busy.value || lifetime.signal.aborted) return;
  busy.value = true;
  clearTimeout(timer);
  try {
    const next = await browserSession(
      props.chat,
      method,
      accept !== undefined
        ? {
            review: state.value?.review?.id ?? "",
            project: state.value?.project ?? "",
            accept,
          }
        : method === "POST"
          ? { origin: origin.value, project: state.value?.project ?? "" }
          : undefined,
      props.chrome,
      lifetime.signal,
    );
    if (lifetime.signal.aborted) return;
    state.value = next;
    if (state.value?.origins?.length && connecting.value) {
      const reopen = connection.value?.open;
      connecting.value = false;
      if (reopen) void nextTick(() => panel.value?.showModal?.());
    }
    error.value = false;
    if (!state.value?.origins?.includes(origin.value))
      origin.value = state.value?.origins?.[0] ?? "";
  } catch {
    if (lifetime.signal.aborted) return;
    clearPreview();
    error.value = true;
  } finally {
    busy.value = false;
    if (
      !lifetime.signal.aborted &&
      (state.value?.origin || (props.chrome && (state.value || error.value)))
    )
      timer = setTimeout(() => update(), state.value?.origin ? 3000 : 15000);
  }
}
function show() {
  panel.value?.showModal();
  void update();
}
onMounted(() => update());
onUnmounted(() => {
  lifetime.abort();
  clearPreview();
  clearTimeout(timer);
});
</script>
