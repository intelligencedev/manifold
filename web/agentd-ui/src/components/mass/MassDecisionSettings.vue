<template>
  <fieldset
    :disabled="disabled"
    class="space-y-3 rounded-lg border border-border p-4"
  >
    <legend class="px-1 text-sm font-semibold">
      Decision model experiment
    </legend>
    <p class="text-xs text-subtle-foreground">
      Shadow judgments observe search and ranking. The generative evaluator
      still controls selection and supplies optimizer feedback. Extra calls add
      cost and latency.
    </p>
    <label class="block text-sm"
      >Mode
      <select
        v-model="config.mode"
        class="mt-1 block w-full rounded border border-border bg-background p-2"
      >
        <option value="off">Off</option>
        <option value="shadow">Shadow — observe only</option>
      </select>
    </label>
    <template v-if="config.mode === 'shadow'">
      <div class="flex flex-wrap gap-2">
        <AppButton
          v-for="endpoint in endpoints.data.value"
          :key="endpoint.protocol"
          type="button"
          size="sm"
          variant="neutral"
          @click="
            config.protocol = endpoint.protocol;
            config.endpoint = endpoint.endpoint;
            config.model = endpoint.model;
            config.apiKeySecret = '';
          "
          >{{ endpoint.label }}</AppButton
        >
      </div>
      <p v-if="endpoints.isError.value" class="text-xs text-destructive">
        Endpoint presets unavailable. Enter the endpoint below.
      </p>
      <div class="grid gap-3 sm:grid-cols-2">
        <label class="text-sm"
          >Protocol<select
            v-model="config.protocol"
            class="mt-1 block w-full rounded border border-border bg-background p-2"
          >
            <option value="systemone">System One (local d3 / Jev)</option>
            <option value="openai">OpenAI Decisions</option>
          </select></label
        >
        <label class="text-sm"
          >Model<input
            v-model="config.model"
            required
            class="mt-1 block w-full rounded border border-border bg-background p-2"
        /></label>
      </div>
      <label class="block text-sm"
        >Endpoint<input
          v-model="config.endpoint"
          required
          type="url"
          class="mt-1 block w-full rounded border border-border bg-background p-2"
      /></label>
      <label class="block text-sm"
        >API key secret<select
          v-model="config.apiKeySecret"
          class="mt-1 block w-full rounded border border-border bg-background p-2"
        >
          <option value="">None (local endpoint)</option>
          <option
            v-for="secret in secrets.data.value"
            :key="secret.name"
            :value="secret.name"
          >
            {{ secret.name }}
          </option>
        </select></label
      >
      <p v-if="secrets.isError.value" class="text-xs text-destructive">
        Could not load named secrets.
      </p>
      <div class="grid gap-3 sm:grid-cols-3">
        <label class="text-xs"
          >Calls per stage<input
            v-model.number="config.maxComparisons"
            type="number"
            min="1"
            max="1000"
            required
            class="mt-1 block w-full rounded border border-border bg-background p-2"
        /></label>
        <label class="text-xs"
          >Timeout (seconds)<input
            v-model.number="config.timeoutSeconds"
            type="number"
            min="1"
            max="120"
            required
            class="mt-1 block w-full rounded border border-border bg-background p-2"
        /></label>
        <label class="text-xs"
          >Maximum input bytes<input
            v-model.number="config.maxInputBytes"
            type="number"
            min="256"
            max="1000000"
            required
            class="mt-1 block w-full rounded border border-border bg-background p-2"
        /></label>
      </div>
      <p class="text-xs text-subtle-foreground">
        Limits reset each search or rank stage. Oversized pairs are skipped
        without truncation. Inputs include report text, artifact paths and
        reported checks, not artifact file contents.
      </p>
    </template>
  </fieldset>
</template>

<script setup lang="ts">
import type { MassDecisionConfig } from "@/api/mass";
import AppButton from "@/components/ui/AppButton.vue";
import { useMassDecisionOptions } from "@/composables/useMassDecisions";
defineProps<{ disabled?: boolean }>();
const config = defineModel<MassDecisionConfig>({ required: true });
const { endpoints, secrets } = useMassDecisionOptions();
</script>
