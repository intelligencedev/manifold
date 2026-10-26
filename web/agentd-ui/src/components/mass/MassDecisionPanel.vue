<template>
  <section class="space-y-4 rounded-lg border border-border bg-surface p-4">
    <div>
      <h3 class="font-semibold">Decision shadow evaluation</h3>
      <p class="mt-1 text-xs text-subtle-foreground">
        Execution → contract checks → generative evaluation + shadow comparison
        → workflow revision
      </p>
    </div>
    <form @submit.prevent="submit">
      <MassDecisionSettings
        v-model="draft"
        :disabled="running || save.isPending.value"
      />
      <AppButton
        type="submit"
        class="mt-3"
        :disabled="running || save.isPending.value"
        >{{
          save.isPending.value ? "Saving…" : "Save experiment settings"
        }}</AppButton
      >
      <p v-if="running" class="mt-2 text-xs text-subtle-foreground">
        Settings can be changed when this phase finishes.
      </p>
      <p
        v-if="save.isError.value"
        role="alert"
        class="mt-2 text-sm text-destructive"
      >
        {{ save.error.value?.message }}
      </p>
      <p v-if="saved" role="status" class="mt-2 text-sm">
        Settings saved. They apply to the next search or rank stage.
      </p>
    </form>
    <div class="grid grid-cols-3 gap-2 text-sm">
      <div class="rounded bg-background p-3">
        <p class="text-xs text-subtle-foreground">Paired agreement</p>
        <strong>{{
          completed.length
            ? `${Math.round((agreements / completed.length) * 100)}%`
            : "—"
        }}</strong>
        <p class="text-xs">{{ completed.length }} valid pairs</p>
      </div>
      <div class="rounded bg-background p-3">
        <p class="text-xs text-subtle-foreground">Control / shadow average</p>
        <strong>{{ mean("primaryMs") }} / {{ mean("elapsedMs") }} ms</strong>
      </div>
      <div class="rounded bg-background p-3">
        <p class="text-xs text-subtle-foreground">Errors / skipped</p>
        <strong
          >{{ records.filter((r) => r.decision?.status === "error").length }} /
          {{ records.filter((r) => r.decision?.status === "skipped").length }}
        </strong>
      </div>
    </div>
    <p class="text-xs text-subtle-foreground">
      Statistics include all recorded configurations below. Agreement is not
      accuracy. Latencies use successful pairs only. Shadow decisions never
      promote champions or choose training data. Token usage, when supplied, is
      in each raw response; monetary cost is not estimated.
    </p>
    <div class="flex items-center justify-between">
      <h4 class="text-sm font-semibold">
        Paired observations ({{ records.length }})
      </h4>
      <AppButton
        type="button"
        size="sm"
        variant="neutral"
        @click="events.refetch()"
        >Refresh observations</AppButton
      >
    </div>
    <p v-if="events.isError.value" class="text-sm text-destructive">
      Could not load observations.
    </p>
    <p v-else-if="!records.length" class="text-sm text-subtle-foreground">
      Enable shadow mode, then run search or rank to collect paired judgments.
    </p>
    <div class="max-h-[640px] space-y-2 overflow-auto">
      <details
        v-for="record in records"
        :key="record.id"
        class="rounded border border-border p-3 text-sm"
      >
        <summary class="cursor-pointer">
          <span class="font-medium"
            >{{ record.decision?.stage }} ·
            {{ record.decision?.config.model }}</span
          >
          · Control {{ record.preference.winner }} / Shadow
          {{ record.decision?.winner || record.decision?.status }}
          <span v-if="record.decision?.status === 'ok'"
            >·
            {{
              record.preference.winner === record.decision.winner
                ? "agree"
                : "DISAGREE"
            }}</span
          >
        </summary>
        <p class="mt-2 text-xs">
          {{ record.createdAt }} · {{ record.decision?.inputBytes }} input bytes
          · {{ record.decision?.elapsedMs.toFixed(1) }} ms
        </p>
        <p
          v-if="record.decision?.probability !== undefined"
          class="mt-2 text-xs"
        >
          Selected option probability:
          {{ (record.decision.probability * 100).toFixed(1) }}% (not validated
          calibration)
        </p>
        <p v-if="record.decision?.error" class="mt-2 text-destructive">
          {{ record.decision.error }}
        </p>
        <p class="mt-2 whitespace-pre-wrap">
          Control feedback:
          {{ record.preference.rationale || "No rationale recorded" }}
        </p>
        <details class="mt-3">
          <summary>Configuration and exact request / response</summary>
          <pre
            class="mt-2 overflow-auto whitespace-pre-wrap break-all rounded bg-background p-3 text-xs"
            >{{ JSON.stringify(record, null, 2) }}</pre
          >
        </details>
      </details>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, toRef, watch } from "vue";
import type { MassDecisionConfig } from "@/api/mass";
import AppButton from "@/components/ui/AppButton.vue";
import MassDecisionSettings from "@/components/mass/MassDecisionSettings.vue";
import { useMassDecisions } from "@/composables/useMassDecisions";
const props = defineProps<{
  studyId: string;
  config?: MassDecisionConfig;
  running: boolean;
}>();
const emit = defineEmits<{ saved: [] }>();
const emptyConfig = (): MassDecisionConfig => ({
  mode: "off",
  protocol: "systemone",
  endpoint: "",
  model: "",
  apiKeySecret: "",
  timeoutSeconds: 30,
  maxComparisons: 50,
  maxInputBytes: 10000,
});
const draft = ref<MassDecisionConfig>({ ...emptyConfig(), ...props.config });
const saved = ref(false);
const { events, save } = useMassDecisions(
  toRef(props, "studyId"),
  toRef(props, "running"),
);
watch(
  () => props.studyId,
  () => {
    draft.value = { ...emptyConfig(), ...props.config };
    saved.value = false;
  },
);
watch(
  () => props.running,
  () => events.refetch(),
);
const records = computed(() =>
  [...(events.data.value?.judgments ?? [])].filter((r) => r.decision).reverse(),
);
const completed = computed(() =>
  records.value.filter((r) => r.decision?.status === "ok"),
);
const agreements = computed(
  () =>
    completed.value.filter((r) => r.decision?.winner === r.preference.winner)
      .length,
);
function mean(key: "primaryMs" | "elapsedMs") {
  return completed.value.length
    ? Math.round(
        completed.value.reduce((sum, r) => sum + (r.decision?.[key] ?? 0), 0) /
          completed.value.length,
      )
    : "—";
}
async function submit() {
  saved.value = false;
  try {
    await save.mutateAsync({ ...draft.value });
    saved.value = true;
    emit("saved");
  } catch {
    /* Mutation error is displayed above. */
  }
}
</script>
