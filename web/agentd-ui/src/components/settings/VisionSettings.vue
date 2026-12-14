<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { listNamedSecrets } from "@/api/secrets";

type ImageSettings = { baseURL: string; model: string; apiKeySecret: string };
const props = defineProps<{ value: unknown; saving: boolean }>();
const emit = defineEmits<{
  save: [group: "imageTool", value: ImageSettings];
}>();
const draft = ref<ImageSettings>({ baseURL: "", model: "", apiKeySecret: "" });
const names = ref<string[]>([]);
const status = ref<"loading" | "failed" | "ready">("loading");
const missing = computed(
  () =>
    !!draft.value.apiKeySecret &&
    !names.value.includes(draft.value.apiKeySecret),
);

watch(
  () => JSON.stringify(props.value ?? {}),
  (snapshot) => {
    const saved = JSON.parse(snapshot) as Partial<ImageSettings>;
    draft.value = {
      baseURL: saved.baseURL ?? "",
      model: saved.model ?? "",
      apiKeySecret: saved.apiKeySecret ?? "",
    };
  },
  { immediate: true },
);

async function refresh() {
  status.value = "loading";
  try {
    const secrets = await listNamedSecrets();
    names.value = secrets
      .filter((s) => s.hasValue !== false)
      .map((s) => s.name);
    status.value = "ready";
  } catch {
    status.value = "failed";
  }
}
onMounted(refresh);
function save() {
  const { baseURL, model, apiKeySecret } = draft.value;
  emit("save", "imageTool", {
    baseURL: baseURL.trim(),
    model: model.trim(),
    apiKeySecret: baseURL.trim() ? apiKeySecret : "",
  });
}
</script>
<template>
  <form
    class="rounded-lg border border-border/70 p-4"
    aria-labelledby="image-settings"
    @submit.prevent="save"
  >
    <fieldset class="min-w-0 space-y-4" :disabled="saving">
      <legend id="image-settings" class="font-semibold">
        Image descriptions
      </legend>
      <p class="text-sm text-subtle-foreground">
        Leave both fields empty to use the calling chat model. A separate
        provider receives the image and question. Use an OpenAI-compatible
        endpoint over HTTPS or local HTTP.
      </p>
      <div class="grid gap-3 sm:grid-cols-2">
        <label class="block space-y-1 text-sm"
          ><span>Image provider URL</span>
          <input
            v-model="draft.baseURL"
            type="url"
            maxlength="2048"
            placeholder="Use chat provider"
            class="w-full rounded border border-border bg-surface px-3 py-2"
            @input="draft.apiKeySecret = ''"
          />
        </label>
        <label class="block space-y-1 text-sm"
          ><span>Image model</span>
          <input
            v-model="draft.model"
            maxlength="512"
            :required="!!draft.baseURL.trim()"
            :placeholder="
              draft.baseURL
                ? 'Required for a separate provider'
                : 'Use chat model'
            "
            class="w-full rounded border border-border bg-surface px-3 py-2"
          />
        </label>
      </div>
      <label class="block space-y-1 text-sm"
        ><span>Image credential</span>
        <select
          v-model="draft.apiKeySecret"
          :disabled="!draft.baseURL.trim()"
          class="w-full rounded border border-border bg-surface px-3 py-2"
        >
          <option value="">
            Use chat credentials only for the same endpoint
          </option>
          <option v-if="missing" :value="draft.apiKeySecret">
            {{ draft.apiKeySecret }}
          </option>
          <option v-for="name in names" :key="name" :value="name">
            {{ name }}
          </option>
        </select>
      </label>
      <p v-if="status === 'failed'" role="alert" class="text-sm">
        Could not load credentials.
        <button type="button" class="underline" @click="refresh">Retry</button>
      </p>
      <p v-else-if="status === 'ready' && missing" role="alert" class="text-sm">
        Credential unavailable. Replace it here or restore it in Secrets.
      </p>
      <p class="text-xs text-subtle-foreground">
        Manage credentials in Secrets. Changing the URL clears the selection.
        Changes take effect after restart.
      </p>
      <div class="flex flex-wrap justify-between gap-3">
        <button
          type="button"
          class="rounded border border-border px-3 py-2 text-sm"
          @click="draft = { baseURL: '', model: '', apiKeySecret: '' }"
        >
          Use chat provider and model
        </button>
        <button
          type="submit"
          class="rounded border border-border px-3 py-2 text-sm font-semibold"
          :disabled="missing"
        >
          Save image settings
        </button>
      </div>
    </fieldset>
  </form>
</template>
