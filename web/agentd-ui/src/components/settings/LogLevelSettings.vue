<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from "vue";
import { apiClient } from "@/api/clientCore";
import AppButton from "@/components/ui/AppButton.vue";

const levels = ["error", "warn", "info", "debug", "trace"] as const;
type Level = (typeof levels)[number];
interface Selection {
  revision: number;
  level: Level;
}
const emit = defineEmits<{ saved: [previous: number, revision: number] }>();
const active = ref<Selection>();
const props = defineProps<{ siblingSave?: [number, number] }>();
watch(
  () => props.siblingSave,
  (pair) => {
    if (pair && active.value?.revision === pair[0])
      active.value.revision = pair[1];
  },
);
const draft = ref<Level>("info");
const busy = ref(false);
const failure = ref("");
const stale = ref(false);
const changed = computed(
  () => active.value && draft.value !== active.value.level,
);
const scope = new AbortController();
const path = "/settings/logging";

async function request(save = false) {
  if (busy.value || (save && (!changed.value || stale.value))) return;
  const previous = active.value;
  const options = { signal: scope.signal };
  busy.value = true;
  failure.value = "";
  try {
    const { data } =
      save && previous
        ? await apiClient.put<Selection>(
            path,
            { revision: previous.revision, level: draft.value },
            options,
          )
        : await apiClient.get<Selection>(path, options);
    if (scope.signal.aborted) return;
    if (
      !Number.isSafeInteger(data?.revision) ||
      data.revision < 0 ||
      !levels.includes(data.level)
    )
      throw new Error("Invalid selection");
    active.value = data;
    draft.value = data.level;
    stale.value = false;
    if (save && previous) emit("saved", previous.revision, data.revision);
  } catch (error) {
    if (scope.signal.aborted) return;
    if ((error as { response?: { status?: number } })?.response?.status === 409)
      stale.value = true;
    failure.value = stale.value
      ? "Settings changed. Reload the current level before saving."
      : "Log level unavailable. Check storage and retry.";
  } finally {
    busy.value = false;
  }
}
onMounted(() => void request());
onBeforeUnmount(() => scope.abort());
</script>
<template>
  <section
    class="mb-6 max-w-2xl space-y-3 rounded-lg border border-border/70 bg-surface-muted/50 p-4 text-sm"
    aria-label="Local logging"
    :aria-busy="busy"
  >
    <h3 class="font-semibold">Local logging</h3>
    <p class="text-subtle-foreground">
      Set the minimum message level for local logs. Run outcomes and summary
      counts are recorded at every level.
    </p>
    <div v-if="active" class="flex flex-wrap items-center gap-3">
      <label for="local-log-level">Log level</label>
      <select
        id="local-log-level"
        v-model="draft"
        class="rounded border border-border bg-surface px-2 py-1"
        :disabled="busy || stale"
      >
        <option v-for="level in levels" :key="level" :value="level">
          {{ level }}
        </option>
      </select>
      <AppButton
        size="sm"
        :disabled="busy || !changed || stale"
        @click="request(true)"
        >Save log level</AppButton
      >
      <AppButton
        v-if="changed && !stale"
        size="sm"
        :disabled="busy"
        @click="draft = active.level"
        >Discard</AppButton
      >
      <span role="status">Active level · {{ active.level }}</span>
    </div>
    <p v-if="failure" role="alert" class="text-danger-foreground">
      {{ failure }}
      <button
        type="button"
        :disabled="busy"
        class="underline"
        @click="request()"
      >
        Reload level
      </button>
    </p>
  </section>
</template>
