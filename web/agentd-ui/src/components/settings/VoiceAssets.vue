<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from "vue";
import {
  voiceAssets,
  type VoiceAssetAction,
  type VoiceAssetState,
} from "@/api/tts";
const emit = defineEmits<{ changed: [] }>();
const status = ref<VoiceAssetState>();
const busy = ref(false);
const confirming = ref(false);
const problem = ref("");
const percent = computed(() =>
  status.value?.total
    ? Math.floor((100 * status.value.received) / status.value.total)
    : 0,
);
let timer = 0;
let disposed = false;
function size(bytes: number) {
  return (bytes / 1048576).toFixed(1) + " MiB";
}
async function run(action: VoiceAssetAction) {
  if (busy.value || disposed) return;
  busy.value = true;
  confirming.value = false;
  problem.value = "";
  window.clearTimeout(timer);
  try {
    const result = await voiceAssets(action);
    if (disposed) return;
    const prior = status.value?.state;
    status.value = result;
    if (result.state === "downloading")
      timer = window.setTimeout(() => void run("status"), 750);
    if (
      action === "remove" ||
      (result.state === "ready" &&
        (prior === "downloading" || action === "install"))
    )
      emit("changed");
  } catch {
    problem.value = "Could not check the local voice model. Retry in a moment.";
  } finally {
    busy.value = false;
  }
}
onMounted(() => void run("status"));
onScopeDispose(() => {
  disposed = true;
  window.clearTimeout(timer);
});
</script>
<template>
  <section
    aria-label="Local voice model"
    class="space-y-2 rounded-lg border border-border p-3 text-sm"
  >
    <h4 class="font-semibold">Supertonic 3 voices</h4>
    <p v-if="status" class="text-xs">
      {{ size(status.stored) }} on this device · {{ size(status.total) }} full
      download from Hugging Face
    </p>
    <div role="status" class="text-xs">
      <p v-if="problem">{{ problem }}</p>
      <template v-else-if="status?.state === 'downloading'">
        <progress
          class="w-full"
          :value="status.received"
          :max="status.total"
          aria-label="Voice model download"
        />
        Downloaded {{ percent }}%
      </template>
      <p v-else-if="status?.state === 'ready'">
        Installed in this profile. Leave the folder blank to use these voices.
      </p>
      <p v-else-if="status?.error">{{ status.error }}</p>
    </div>
    <div class="flex flex-wrap items-center gap-3 text-xs">
      <button
        v-if="problem"
        type="button"
        class="underline"
        @click="run('status')"
      >
        Retry
      </button>
      <button
        v-else-if="status?.state === 'downloading'"
        type="button"
        :disabled="busy"
        class="underline"
        @click="run('cancel')"
      >
        Cancel download
      </button>
      <template v-else-if="confirming">
        <span
          >Remove the downloaded voices from this profile? Custom folders will
          stay in place.</span
        >
        <button type="button" class="underline" @click="run('remove')">
          Confirm removal
        </button>
        <button type="button" class="underline" @click="confirming = false">
          Keep voices
        </button>
      </template>
      <template v-else-if="status">
        <button
          v-if="status.state !== 'ready'"
          type="button"
          class="underline"
          :disabled="busy"
          @click="run('install')"
        >
          {{ status.stored ? "Resume download" : "Download voices" }}
        </button>
        <button
          v-if="status.stored"
          type="button"
          :disabled="busy"
          class="underline"
          @click="confirming = true"
        >
          Remove download
        </button>
      </template>
    </div>
  </section>
</template>
