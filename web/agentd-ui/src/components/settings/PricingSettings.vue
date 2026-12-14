<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { apiClient } from "@/api/clientCore";
import AppButton from "@/components/ui/AppButton.vue";

interface Rule {
  provider: "openai" | "anthropic" | "google";
  model: string;
  currency: string;
  from: string;
  input: number | "";
  output: number | "";
  cached?: number | "";
}
interface Pricing {
  revision: number;
  rules: Rule[];
}
const props = defineProps<{ siblingSave?: [number, number] }>();
const emit = defineEmits<{ saved: [previous: number, revision: number] }>();
const active = ref<Pricing>();
const draft = ref<Rule[]>([]);
const scope = new AbortController();
const busy = ref(false);
const stale = ref(false);
const failure = ref("");
const saved = ref(false);
const path = "/settings/pricing";
const fields = ["input", "output", "cached"] as const;
const rules = computed(() =>
  draft.value.map((r) => ({
    ...r,
    cached: r.cached === "" ? undefined : r.cached,
  })),
);
const changed = computed(
  () =>
    !!active.value &&
    JSON.stringify(rules.value) !== JSON.stringify(active.value.rules),
);
const validPrice = (n: unknown) => typeof n === "number" && n >= 0 && n <= 1e9;
const problem = computed(() => {
  const seen = new Set<string>();
  for (const r of rules.value) {
    if (
      !r.model ||
      !/^\S+$/.test(r.model) ||
      !r.from ||
      !/^[A-Z]{3}$/.test(r.currency) ||
      !validPrice(r.input) ||
      !validPrice(r.output) ||
      (r.cached !== undefined && !validPrice(r.cached))
    )
      return "Enter a model, date, three-letter currency and nonnegative rates.";
    const key = JSON.stringify([r.provider, r.model, r.from]);
    if (seen.has(key))
      return "Use one rate per provider, model and effective date.";
    seen.add(key);
  }
  return "";
});
watch(
  () => props.siblingSave,
  (pair) => {
    if (pair && active.value?.revision === pair[0])
      active.value.revision = pair[1];
  },
);
function discard() {
  draft.value = active.value?.rules.map((rule) => ({ ...rule })) ?? [];
  failure.value = "";
  saved.value = false;
}
function add() {
  draft.value.push({
    provider: "openai",
    model: "",
    currency: "",
    from: new Date().toISOString().slice(0, 10),
    input: "",
    output: "",
  });
}
async function request(save = false) {
  if (busy.value || (save && (!changed.value || problem.value || stale.value)))
    return;
  const previous = active.value?.revision;
  const options = { signal: scope.signal };
  busy.value = true;
  failure.value = "";
  saved.value = false;
  try {
    const { data } = save
      ? await apiClient.put<Pricing>(
          path,
          { revision: previous, rules: rules.value },
          options,
        )
      : await apiClient.get<Pricing>(path, options);
    if (scope.signal.aborted) return;
    if (
      !Number.isSafeInteger(data?.revision) ||
      data.revision < 0 ||
      !Array.isArray(data.rules)
    )
      throw new Error("Invalid pricing response");
    active.value = data;
    stale.value = false;
    discard();
    if (save && previous !== undefined) {
      saved.value = true;
      emit("saved", previous, data.revision);
    }
  } catch (error) {
    if (scope.signal.aborted) return;
    const status = (error as { response?: { status?: number } })?.response
      ?.status;
    stale.value = status === 409;
    failure.value = stale.value
      ? "Settings changed. Reload rates before saving."
      : status === 400
        ? "Check the model name, dates and rates."
        : save
          ? "Could not save rates. Your changes are still here."
          : "Could not load rates.";
  } finally {
    busy.value = false;
  }
}
onMounted(() => request());
onBeforeUnmount(() => scope.abort());
</script>
<template>
  <section
    aria-labelledby="rate-heading"
    class="mb-6 max-w-2xl space-y-3 rounded-lg border border-border/70 bg-surface p-4 text-sm"
  >
    <h3 id="rate-heading" class="font-semibold">API cost estimates</h3>
    <p>
      Enter the price per million tokens for a metered model on a provider’s
      direct API. Overview uses measured tokens from new requests only. Saved
      estimates keep their original rates.
    </p>
    <p class="text-xs text-muted-foreground">
      The latest effective date in UTC applies. Leave cached input blank to use
      the input rate. Local servers, proxies and subscriptions are excluded.
    </p>
    <template v-if="active">
      <fieldset
        v-for="(rule, i) in draft"
        :key="i"
        class="grid gap-3 rounded border border-border p-3 sm:grid-cols-2"
        :disabled="busy || stale"
      >
        <legend class="px-1">Rate {{ i + 1 }}</legend>
        <label
          >Provider<select v-model="rule.provider">
            <option value="openai">OpenAI</option>
            <option value="anthropic">Anthropic</option>
            <option value="google">Google</option>
          </select></label
        >
        <label
          >Exact model ID<input
            v-model.trim="rule.model"
            maxlength="128"
            autocomplete="off"
            spellcheck="false"
        /></label>
        <label>Effective from<input v-model="rule.from" type="date" /></label>
        <label
          >Currency<input
            :value="rule.currency"
            placeholder="USD"
            maxlength="3"
            @input="
              rule.currency = ($event.target as HTMLInputElement).value
                .trim()
                .toUpperCase()
            "
        /></label>
        <label v-for="field in fields" :key="field"
          >{{
            field === "cached"
              ? "Cached input (optional)"
              : field === "input"
                ? "Input"
                : "Output"
          }}<input
            v-model.number="rule[field]"
            type="number"
            min="0"
            max="1000000000"
            step="any"
        /></label>
        <button
          type="button"
          class="halo-focus self-end justify-self-start p-2 text-accent"
          :aria-label="'Remove rate ' + (i + 1)"
          @click="draft.splice(i, 1)"
        >
          Remove
        </button>
      </fieldset>
      <div class="flex flex-wrap items-center gap-3">
        <AppButton
          size="sm"
          :disabled="busy || stale || draft.length >= 32"
          @click="add"
          >Add rate</AppButton
        >
        <AppButton
          size="sm"
          :disabled="busy || stale || !changed || !!problem"
          @click="request(true)"
          >Save rates</AppButton
        >
        <AppButton
          v-if="changed && !stale"
          size="sm"
          :disabled="busy"
          @click="discard"
          >Discard</AppButton
        >
        <span v-if="saved && !changed" role="status">Rates saved</span>
      </div>
      <p v-if="changed && problem" role="status">{{ problem }}</p>
    </template>
    <p v-if="failure" role="alert">
      {{ failure }}
      <button
        type="button"
        class="underline"
        :disabled="busy"
        @click="request()"
      >
        Reload rates
      </button>
    </p>
  </section>
</template>
<style scoped>
label {
  display: grid;
  gap: 0.25rem;
  min-width: 0;
}
input,
select {
  width: 100%;
  min-width: 0;
  border: 1px solid rgb(var(--color-border));
  background: transparent;
  border-radius: 0.25rem;
  padding: 0.375rem;
}
</style>
