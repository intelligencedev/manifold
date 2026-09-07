<template>
  <!-- Leaf values render as a single labelled control. Objects render as a flat
       grid of leaves plus captioned sub-groups, so a config tree reads as one
       form instead of a stack of bordered boxes repeating the same words. -->
  <div :class="isScalar || isBoolean ? 'space-y-1' : 'space-y-3'">
    <label
      v-if="isScalar && !isBoolean"
      :for="fieldID"
      class="field-label"
      :title="qualifier"
    >
      {{ formattedLabel }}
    </label>

    <label
      v-if="isBoolean"
      class="flex items-center gap-2 py-1 text-sm text-foreground"
    >
      <input
        :id="fieldID"
        :checked="model === true"
        type="checkbox"
        class="h-4 w-4 shrink-0"
        @change="model = ($event.target as HTMLInputElement).checked"
      />
      <span class="min-w-0 truncate" :title="qualifier">{{
        formattedLabel
      }}</span>
    </label>

    <select
      v-else-if="model === null"
      :id="fieldID"
      :value="'inherit'"
      class="field-input"
      @change="updateNullableBoolean"
    >
      <option value="inherit">Inherit default</option>
      <option value="true">Enabled</option>
      <option value="false">Disabled</option>
    </select>

    <input
      v-else-if="typeof model === 'number'"
      :id="fieldID"
      :value="model"
      type="number"
      class="field-input"
      @input="model = Number(($event.target as HTMLInputElement).value)"
    />

    <textarea
      v-else-if="isLongText"
      :id="fieldID"
      :value="displayString"
      rows="4"
      class="field-input resize-y font-mono text-xs"
      @input="updateString(($event.target as HTMLTextAreaElement).value)"
    ></textarea>

    <!-- A *apiKeySecret field names a stored secret; it does not hold one. A
         masked text box hid which secret was selected and invited pasting a raw
         credential into config.yaml, so it gets the same picker the specialist
         editor uses. flex wrapper: DropdownSelect's root is inline-flex, whose
         line box would otherwise sit lower than the plain inputs beside it. -->
    <div
      v-else-if="isSecretReference && typeof model === 'string'"
      class="flex"
    >
      <DropdownSelect
        :id="fieldID"
        :model-value="displayString"
        :options="secretOptions"
        :disabled="secretsLoading"
        class="w-full"
        :aria-label="`Named secret for ${formattedLabel}`"
        @update:model-value="model = $event"
      />
    </div>

    <input
      v-else-if="typeof model === 'string'"
      :id="fieldID"
      :value="displayString"
      :type="isSensitive ? 'password' : isURL ? 'url' : 'text'"
      :placeholder="isSensitive && model === '[REDACTED]' ? 'Configured' : ''"
      autocomplete="off"
      class="field-input"
      @input="updateString(($event.target as HTMLInputElement).value)"
    />

    <!-- LLM client: one provider select, then only that provider's fields. -->
    <div v-else-if="isLLMClient" class="space-y-3">
      <p v-if="!root" class="field-group-caption">{{ formattedLabel }}</p>
      <div v-if="!providerOverride" class="space-y-1 sm:max-w-xs">
        <label :for="`${fieldID}-provider`" class="field-label">Provider</label>
        <select
          :id="`${fieldID}-provider`"
          data-llm-provider
          :value="selectedProvider"
          class="field-input"
          @change="updateProvider"
        >
          <option
            v-for="option in llmProviderOptions"
            :key="option.value"
            :value="option.value"
          >
            {{ option.label }}
          </option>
        </select>
      </div>
      <p v-else class="text-xs text-subtle-foreground">
        Showing {{ selectedProviderLabel }} settings, following the provider
        selected above.
      </p>
      <ConfigValueField
        :label="activeProviderBackend"
        :model-value="activeProviderConfig"
        :depth="depth + 1"
        :qualifier="selectedProviderLabel"
        root
        @update:model-value="updateObject(activeProviderBackend, $event)"
      />
    </div>

    <div v-else-if="isArray" class="space-y-2">
      <p v-if="!root" class="field-group-caption">{{ formattedLabel }}</p>
      <p v-if="!arrayValue.length" class="text-xs text-faint-foreground">
        None configured.
      </p>
      <div
        v-for="(item, index) in arrayValue"
        :key="index"
        class="flex items-start gap-2"
      >
        <ConfigValueField
          v-if="isComplex(item)"
          :label="`${label} ${index + 1}`"
          :model-value="item"
          :depth="depth + 1"
          class="min-w-0 flex-1"
          root
          @update:model-value="updateArray(index, $event)"
        />
        <input
          v-else
          :value="String(item ?? '')"
          type="text"
          class="field-input min-w-0 flex-1"
          @input="updateArray(index, ($event.target as HTMLInputElement).value)"
        />
      </div>
    </div>

    <!-- Object: leaves first in a dense grid, then each sub-object as a
         captioned block. Sub-objects deeper than one level are flattened into
         the same grid with a qualified label, which is what kept the old
         editor from turning into boxes inside boxes. -->
    <div v-else class="space-y-4">
      <p v-if="!root" class="field-group-caption">{{ formattedLabel }}</p>

      <div
        v-if="leafEntries.length"
        class="grid gap-x-4 gap-y-3 sm:grid-cols-2 xl:grid-cols-3"
      >
        <ConfigValueField
          v-for="entry in leafEntries"
          :key="entry.key"
          :label="entry.key"
          :model-value="entry.value"
          :depth="depth + 1"
          :qualifier="entry.qualifier"
          :class="spanClassFor(entry.value)"
          @update:model-value="entry.update($event)"
        />
      </div>

      <div
        v-for="entry in groupEntries"
        :key="entry.key"
        class="space-y-3 border-t border-border/40 pt-3"
      >
        <p class="field-group-caption">{{ entry.caption }}</p>
        <ConfigValueField
          :label="entry.key"
          :model-value="entry.value"
          :depth="depth + 1"
          root
          @update:model-value="updateObject(entry.key, $event)"
        />
      </div>

      <p
        v-if="!leafEntries.length && !groupEntries.length"
        class="text-xs text-faint-foreground"
      >
        Nothing configured.
      </p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, inject, watch } from "vue";
import DropdownSelect from "@/components/DropdownSelect.vue";
import {
  namedSecretsKey,
  namedSecretsLoadingKey,
} from "@/components/settings/namedSecretsInjection";
import {
  llmProviderBackend,
  llmProviderOptions,
} from "@/constants/llmProviders";

defineOptions({ name: "ConfigValueField" });

const props = withDefaults(
  defineProps<{
    label: string;
    modelValue: unknown;
    /** Suppresses the group caption when the container already names it. */
    root?: boolean;
    /** Nesting level; past MAX_GROUP_DEPTH sub-objects flatten inline. */
    depth?: number;
    /** Parent path shown as a tooltip on flattened fields. */
    qualifier?: string;
    /**
     * Provider owned by an outer control. When set, the LLM-client editor hides
     * its own provider select and follows this value, so a page never shows two
     * provider pickers for the same client.
     */
    providerOverride?: string;
  }>(),
  { root: false, depth: 0, qualifier: "", providerOverride: "" },
);
const emit = defineEmits<{ "update:modelValue": [value: unknown] }>();

/** One captioned block deep; anything deeper folds into the parent grid. */
const MAX_GROUP_DEPTH = 1;

type LeafEntry = {
  key: string;
  value: unknown;
  qualifier: string;
  update: (value: unknown) => void;
};

const model = computed({
  get: () => props.modelValue,
  set: (value: unknown) => emit("update:modelValue", value),
});
const fieldID = computed(
  () => `config-${props.label.replaceAll(/[^a-zA-Z0-9]+/g, "-").toLowerCase()}`,
);
const formattedLabel = computed(() => formatLabel(props.label));
const isBoolean = computed(() => typeof model.value === "boolean");
const isArray = computed(() => Array.isArray(model.value));
const isLLMClient = computed(() => {
  const value = model.value;
  return (
    isObject(value) &&
    typeof value.provider === "string" &&
    ["openai", "anthropic", "google"].some((key) => key in value)
  );
});
const isScalar = computed(
  () => model.value === null || typeof model.value !== "object",
);
const isSensitive = computed(() =>
  /key|secret|token|password|authorization/i.test(props.label),
);
// Exactly the key family internal/observability/redact.go exempts from
// redaction: these hold the operator-chosen NAME of a secret, so they arrive in
// the clear and can be shown. Anything broader (clientSecret, tokenSecret)
// holds the credential itself and must stay a masked input.
const isSecretReference = computed(() =>
  props.label
    .toLowerCase()
    .replaceAll(/[^a-z]/g, "")
    .endsWith("apikeysecret"),
);
const injectedSecrets = inject(namedSecretsKey, null);
const injectedSecretsLoading = inject(namedSecretsLoadingKey, null);
const secretsLoading = computed(() => injectedSecretsLoading?.value ?? false);
const secretOptions = computed(() => {
  const options = [
    { id: "", label: "None", value: "" },
    ...(injectedSecrets?.value ?? [])
      .filter((secret) => secret.name)
      .map((secret) => ({
        id: secret.name,
        label: secret.description
          ? `${secret.name} — ${secret.description}`
          : secret.name,
        value: secret.name,
      })),
  ];
  // Keep a stale reference selectable so saving does not silently drop it.
  const selected = displayString.value.trim();
  if (selected && !options.some((option) => option.value === selected)) {
    options.push({
      id: selected,
      label: `${selected} (missing secret)`,
      value: selected,
    });
  }
  return options;
});
const isURL = computed(() => /url|endpoint|dsn/i.test(props.label));
const isLongText = computed(
  () =>
    typeof model.value === "string" &&
    /prompt|instruction|system|justification|description/i.test(props.label),
);
const displayString = computed(() =>
  isSensitive.value && model.value === "[REDACTED]"
    ? ""
    : String(model.value ?? ""),
);
const arrayValue = computed(() =>
  Array.isArray(model.value) ? model.value : [],
);
const objectValue = computed<Record<string, unknown>>(() =>
  isObject(model.value) ? model.value : {},
);

/**
 * Scalars of this object, plus — once past MAX_GROUP_DEPTH — the scalars of its
 * sub-objects hoisted in with a qualified label, so deep config trees stay a
 * single grid instead of nesting further.
 */
const leafEntries = computed<LeafEntry[]>(() => {
  const entries: LeafEntry[] = [];
  for (const [key, value] of Object.entries(objectValue.value)) {
    if (!isGroup(value)) {
      entries.push({
        key,
        value,
        qualifier: props.qualifier,
        update: (next) => updateObject(key, next),
      });
      continue;
    }
    if (props.depth < MAX_GROUP_DEPTH) continue;
    for (const [childKey, childValue] of Object.entries(
      value as Record<string, unknown>,
    )) {
      if (isGroup(childValue)) continue;
      entries.push({
        key: childKey,
        value: childValue,
        qualifier: [props.qualifier, formatLabel(key)]
          .filter(Boolean)
          .join(" · "),
        update: (next) =>
          updateObject(key, {
            ...(value as Record<string, unknown>),
            [childKey]: next,
          }),
      });
    }
  }
  return entries;
});

/** Sub-objects rendered as their own captioned block (first level only). */
const groupEntries = computed(() =>
  props.depth < MAX_GROUP_DEPTH
    ? Object.entries(objectValue.value)
        .filter(([, value]) => isGroup(value))
        .map(([key, value]) => ({
          key,
          value,
          caption: [props.qualifier, formatLabel(key)]
            .filter(Boolean)
            .join(" · "),
        }))
    : [],
);

const selectedProvider = computed(() => {
  const provider = String(
    props.providerOverride || objectValue.value.provider || "openai",
  );
  return llmProviderOptions.some((option) => option.value === provider)
    ? provider
    : "openai";
});
const selectedProviderLabel = computed(
  () =>
    llmProviderOptions.find((option) => option.value === selectedProvider.value)
      ?.label ?? "OpenAI / compatible",
);
const activeProviderBackend = computed(() =>
  llmProviderBackend(selectedProvider.value),
);
const activeProviderConfig = computed(
  () => objectValue.value[activeProviderBackend.value] ?? {},
);

// Keep the edited object's provider aligned with the outer control, so saving
// this group cannot write back the provider it replaced.
watch(
  () => [props.providerOverride, isLLMClient.value, objectValue.value.provider],
  () => {
    const override = props.providerOverride;
    if (!override || !isLLMClient.value) return;
    if (objectValue.value.provider === override) return;
    updateObject("provider", override);
  },
  { immediate: true },
);

function formatLabel(value: string): string {
  return value
    .replaceAll(/([a-z])([A-Z])/g, "$1 $2")
    .replaceAll(/[_-]/g, " ")
    .replace(/^./, (letter) => letter.toUpperCase());
}

/** Long text and nested editors need the full row; scalars share it. */
function spanClassFor(value: unknown): string {
  return typeof value === "string" && value.length > 80
    ? "sm:col-span-2 xl:col-span-3"
    : "";
}

function updateString(value: string) {
  if (isSensitive.value && value === "" && model.value === "[REDACTED]") return;
  model.value = value;
}

function updateNullableBoolean(event: Event) {
  const value = (event.target as HTMLSelectElement).value;
  model.value = value === "inherit" ? null : value === "true";
}

function updateProvider(event: Event) {
  updateObject("provider", (event.target as HTMLSelectElement).value);
}

function updateArray(index: number, value: unknown) {
  const next = [...arrayValue.value];
  next[index] = value;
  model.value = next;
}

function updateObject(key: string, value: unknown) {
  model.value = { ...objectValue.value, [key]: value };
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** Objects and arrays get their own block; null/scalars stay inline. */
function isGroup(value: unknown): boolean {
  return typeof value === "object" && value !== null;
}

function isComplex(value: unknown): boolean {
  return typeof value === "object" && value !== null;
}
</script>
