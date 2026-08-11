<script setup lang="ts">
import { computed } from "vue";

defineOptions({ name: "ProviderEndpointFields" });

const props = withDefaults(
  defineProps<{
    idPrefix: string;
    baseUrl: string;
    model: string;
    path: string;
    apiHeader: string;
    apiKey: string;
    basePlaceholder?: string;
    modelPlaceholder?: string;
    pathPlaceholder?: string;
    headerPlaceholder?: string;
  }>(),
  {
    basePlaceholder: "",
    modelPlaceholder: "",
    pathPlaceholder: "",
    headerPlaceholder: "",
  },
);

const emit = defineEmits<{
  "update:baseUrl": [value: string];
  "update:model": [value: string];
  "update:path": [value: string];
  "update:apiHeader": [value: string];
  "update:apiKey": [value: string];
}>();

const fieldID = (name: string) => `${props.idPrefix}-${name}`;

const baseUrl = computed({
  get: () => props.baseUrl,
  set: (v) => emit("update:baseUrl", v),
});
const model = computed({
  get: () => props.model,
  set: (v) => emit("update:model", v),
});
const path = computed({
  get: () => props.path,
  set: (v) => emit("update:path", v),
});
const apiHeader = computed({
  get: () => props.apiHeader,
  set: (v) => emit("update:apiHeader", v),
});
const apiKey = computed({
  get: () => props.apiKey,
  set: (v) => emit("update:apiKey", v),
});
</script>

<template>
  <div class="space-y-4">
    <!-- Optional leading control (e.g. an "Enabled" toggle) -->
    <slot name="toggle" />

    <div class="grid gap-4 grid-cols-6">
      <div class="space-y-1 col-span-3">
        <label
          :for="fieldID('base')"
          class="block truncate whitespace-nowrap font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
        >
          Base URL
        </label>
        <input
          :id="fieldID('base')"
          v-model="baseUrl"
          type="url"
          :placeholder="basePlaceholder"
          class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
        />
      </div>
      <div class="space-y-1 col-span-2">
        <label
          :for="fieldID('model')"
          class="block truncate whitespace-nowrap font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
        >
          Model
        </label>
        <input
          :id="fieldID('model')"
          v-model="model"
          type="text"
          :placeholder="modelPlaceholder"
          class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
        />
      </div>
      <div class="space-y-1 col-span-1">
        <label
          :for="fieldID('path')"
          class="block truncate whitespace-nowrap font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
        >
          Path
        </label>
        <input
          :id="fieldID('path')"
          v-model="path"
          type="text"
          :placeholder="pathPlaceholder"
          class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
        />
      </div>
      <div class="space-y-1 col-span-3">
        <label
          :for="fieldID('header')"
          class="block truncate whitespace-nowrap font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
        >
          API Header
        </label>
        <input
          :id="fieldID('header')"
          v-model="apiHeader"
          type="text"
          :placeholder="headerPlaceholder"
          class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
        />
      </div>
      <!-- apiKey slot: sections that store the credential as a named secret
           replace this input with a secret picker. -->
      <div class="space-y-1 col-span-3">
        <slot name="apiKey">
          <label
            :for="fieldID('key')"
            class="block truncate whitespace-nowrap font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
          >
            API Key
          </label>
          <input
            :id="fieldID('key')"
            v-model="apiKey"
            type="password"
            autocomplete="off"
            class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
          />
        </slot>
      </div>
    </div>

    <!-- Section-specific extras (instructions, additional headers, …) -->
    <slot name="extra" />
  </div>
</template>
