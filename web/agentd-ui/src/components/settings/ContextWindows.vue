<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";

type WindowSettings = {
  contextWindows: Record<string, number>;
  defaultContextWindowTokens: number;
};
type Row = { key: number; model: string; tokens: number | "" };

const props = defineProps<{ value: unknown; saving: boolean }>();
const emit = defineEmits<{ save: [group: "models", value: WindowSettings] }>();
const list = ref<HTMLElement>();
const rows = ref<Row[]>([]);
const fallback = ref<number | "">(0);
const error = ref("");
let nextKey = 0;

// An unrelated settings save replaces the enclosing DTO. Compare the two
// actual values to keep a draft while the user edits provider options.
const source = computed(() => JSON.stringify(props.value ?? {}));
watch(
  source,
  (snapshot) => {
    const saved = JSON.parse(snapshot) as Partial<WindowSettings>;
    rows.value = Object.entries(saved.contextWindows ?? {}).map(
      ([model, tokens]) => ({ key: nextKey++, model, tokens }),
    );
    fallback.value = saved.defaultContextWindowTokens ?? 0;
    error.value = "";
  },
  { immediate: true },
);

function focusRow(index: number) {
  void nextTick(() => {
    const names =
      list.value?.querySelectorAll<HTMLInputElement>('input[type="text"]');
    (
      names?.[index] ??
      list.value?.querySelector<HTMLButtonElement>("[data-add]")
    )?.focus();
  });
}
function add() {
  rows.value.push({ key: nextKey++, model: "", tokens: "" });
  focusRow(rows.value.length - 1);
}
function remove(index: number) {
  rows.value.splice(index, 1);
  focusRow(Math.min(index, rows.value.length - 1));
}

function validCount(value: number | "", min: number): value is number {
  return (
    typeof value === "number" &&
    Number.isInteger(value) &&
    value >= min &&
    value <= 2147483647
  );
}
function save() {
  if (props.saving) return;
  error.value = "";
  if (!validCount(fallback.value, 0)) {
    error.value =
      "Use a whole number for the default, or 0 for the built-in limit.";
    return;
  }
  const windows = new Map<string, number>();
  for (const row of rows.value) {
    const name = row.model.trim();
    if (!name || new TextEncoder().encode(name).length > 512) {
      error.value = "Enter a model name of up to 512 bytes for each row.";
      return;
    }
    if (windows.has(name)) {
      error.value = "List each model only once.";
      return;
    }
    if (!validCount(row.tokens, 1)) {
      error.value = "Enter a positive whole number of tokens for each model.";
      return;
    }
    windows.set(name, row.tokens);
  }
  emit("save", "models", {
    contextWindows: Object.fromEntries(windows),
    defaultContextWindowTokens: fallback.value,
  });
}
</script>

<template>
  <form
    ref="list"
    class="rounded-lg border border-border/70 p-4"
    aria-labelledby="windows-title"
    novalidate
    @submit.prevent="save"
    @input="error = ''"
  >
    <fieldset class="min-w-0 space-y-4" :disabled="saving">
      <legend id="windows-title" class="font-semibold">
        Model context windows
      </legend>
      <p class="text-sm text-subtle-foreground">
        Match the model name exactly. Each entry replaces its built-in token
        limit. Remove an entry to restore the built-in limit.
      </p>
      <label class="block max-w-xs space-y-1 text-sm">
        <span>Default for unknown models</span>
        <input
          v-model.number="fallback"
          type="number"
          min="0"
          step="1"
          class="w-full rounded border border-border bg-surface px-3 py-2"
          aria-describedby="windows-default"
        />
        <span id="windows-default" class="block text-xs text-subtle-foreground"
          >Use 0 for the app default.</span
        >
      </label>
      <div class="space-y-2">
        <div
          v-for="(row, index) in rows"
          :key="row.key"
          class="grid gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(8rem,0.6fr)_auto] items-end"
        >
          <label class="space-y-1 text-sm">
            <span>Model</span>
            <input
              v-model="row.model"
              type="text"
              :aria-label="'Model ' + (index + 1)"
              class="w-full rounded border border-border bg-surface px-3 py-2"
              spellcheck="false"
              autocomplete="off"
            />
          </label>
          <label class="space-y-1 text-sm">
            <span>Window in tokens</span>
            <input
              v-model.number="row.tokens"
              type="number"
              min="1"
              step="1"
              :aria-label="'Window ' + (index + 1) + ' in tokens'"
              class="w-full rounded border border-border bg-surface px-3 py-2"
            />
          </label>
          <button
            type="button"
            class="rounded border border-border px-3 py-2 text-sm"
            :aria-label="'Remove model ' + (index + 1)"
            @click="remove(index)"
          >
            Remove
          </button>
        </div>
      </div>
      <p v-if="error" role="alert" class="text-sm text-danger-foreground">
        {{ error }}
      </p>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <button
          data-add
          type="button"
          class="rounded border border-border px-3 py-2 text-sm"
          @click="add"
        >
          Add model
        </button>
        <button
          type="submit"
          class="rounded border border-border px-3 py-2 text-sm font-semibold"
        >
          Save context windows
        </button>
      </div>
    </fieldset>
  </form>
</template>
