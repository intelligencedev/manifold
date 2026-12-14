<script setup lang="ts">
import { computed } from "vue";
import { SECRET_MASK } from "@/api/mcp";

const props = withDefaults(
  defineProps<{
    modelValue: Record<string, string>;
    secretKeys?: string[];
    label: string;
    keyPlaceholder?: string;
    hint?: string;
    confidential?: boolean;
  }>(),
  { secretKeys: () => [], keyPlaceholder: "KEY", hint: "" },
);

const emit = defineEmits<{
  "update:modelValue": [value: Record<string, string>];
}>();

// Server-held secrets arrive as names only, so show a mask: the user can see
// that a secret is configured without its value ever reaching the client.
const rows = computed<[string, string][]>(() => {
  const merged: Record<string, string> = { ...props.modelValue };
  for (const key of props.secretKeys) {
    if (!Object.hasOwn(merged, key)) merged[key] = SECRET_MASK;
  }
  return Object.entries(merged);
});

const isSecret = (key: string) => props.secretKeys.includes(key);

function emitRows(next: Record<string, string>) {
  emit("update:modelValue", next);
}

function updateKey(oldKey: string, newKey: string) {
  if (
    isSecret(oldKey) ||
    (oldKey !== newKey && rows.value.some(([key]) => key === newKey))
  )
    return;
  const next: Record<string, string> = Object.create(null);
  for (const [key, value] of rows.value) {
    next[key === oldKey ? newKey : key] = value;
  }
  emitRows(next);
}

function updateValue(key: string, value: string) {
  emitRows({
    ...Object.fromEntries(rows.value),
    [key]: isSecret(key) && value === "" ? SECRET_MASK : value,
  });
}

// Focusing a saved secret is a read. Only an explicit removal emits
// the empty value the server understands as a deletion.
function removeRow(key: string) {
  const next = Object.fromEntries(rows.value);
  if (isSecret(key)) next[key] = next[key] === "" ? SECRET_MASK : "";
  else delete next[key];
  emitRows(next);
}

function addRow() {
  emitRows({ ...Object.fromEntries(rows.value), "": "" });
}
</script>

<template>
  <div class="flex flex-col gap-2">
    <label
      class="font-mono text-[11px] uppercase tracking-[0.08em] text-faint-foreground"
    >
      {{ label }}
    </label>
    <p v-if="hint" class="text-[11px] text-faint-foreground">{{ hint }}</p>
    <div
      v-for="[key, value] in rows"
      :key="key"
      class="flex items-center gap-2"
      :data-test="`row-${key}`"
    >
      <input
        class="w-1/3 rounded-sm border border-border bg-surface-muted px-2 py-1 font-mono text-[12px]"
        :value="key"
        :readonly="isSecret(key)"
        :placeholder="keyPlaceholder"
        :aria-label="`${label} name`"
        @change="updateKey(key, ($event.target as HTMLInputElement).value)"
      />
      <input
        class="flex-1 rounded-sm border border-border bg-surface-muted px-2 py-1 font-mono text-[12px]"
        :type="
          confidential ||
          isSecret(key) ||
          /key|token|secret|password|credential|auth/i.test(key)
            ? 'password'
            : 'text'
        "
        :value="isSecret(key) && value === SECRET_MASK ? '' : value"
        :placeholder="
          isSecret(key)
            ? value === ''
              ? 'Removed on save'
              : SECRET_MASK
            : 'value'
        "
        autocomplete="off"
        :aria-label="`${label} value`"
        @input="updateValue(key, ($event.target as HTMLInputElement).value)"
      />
      <button
        type="button"
        class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
        :data-test="`remove-${key}`"
        @click="removeRow(key)"
      >
        {{ isSecret(key) && value === "" ? "Undo removal" : "Remove" }}
      </button>
    </div>
    <button
      type="button"
      data-test="add-row"
      class="self-start rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
      @click="addRow"
    >
      Add
    </button>
  </div>
</template>
