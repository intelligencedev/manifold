<script setup lang="ts">
import { onMounted, ref } from "vue";
import { apiClient } from "@/api/client";
import { llmProviderOptions } from "@/constants/llmProviders";
import AppButton from "@/components/ui/AppButton.vue";

type Connection = {
  id: string;
  name: string;
  provider: string;
  address: string;
  key: string;
};
type List = { revision: number; connections: Connection[] };
defineProps<{ secrets?: { name: string }[] }>();
const emit = defineEmits<{ choose: [connection: Connection] }>();
const url = "/settings/connections";
const state = ref<List>();
const busy = ref(false);
const error = ref("");
const editing = ref<Connection>();
const providers = llmProviderOptions.filter((p) => p.auth !== "oauth");
async function load() {
  try {
    state.value = (await apiClient.get<List>(url)).data;
    error.value = "";
  } catch {
    error.value = "Could not load saved connections.";
  }
}
onMounted(load);
function choose(event: Event) {
  const select = event.target as HTMLSelectElement;
  const connection = state.value?.connections.find(
    (c) => c.id === select.value,
  );
  if (connection) emit("choose", connection);
  select.value = "";
}
function newConnection() {
  const provider = providers[0]!;
  editing.value = {
    id: crypto.randomUUID(),
    name: "",
    provider: provider.value,
    address: provider.baseURL || "",
    key: "",
  };
}
async function save(id: string, replacement?: Connection) {
  if (!state.value || busy.value) return;
  busy.value = true;
  const connections = state.value.connections.filter((c) => c.id !== id);
  if (replacement) connections.push(replacement);
  try {
    state.value = (
      await apiClient.put<List>(url, {
        revision: state.value.revision,
        connections,
      })
    ).data;
    editing.value = undefined;
    error.value = "";
  } catch {
    await load();
    error.value = "Could not save. Check the name and endpoint, then retry.";
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section v-if="secrets" class="space-y-3 text-sm">
    <h3 class="font-semibold">Saved connections</h3>
    <p class="text-xs text-muted-foreground">
      Reuse a provider and a named secret in model setup or an agent. Removing a
      connection keeps its secret and existing agents.
    </p>
    <div
      v-for="item in state?.connections"
      :key="item.id"
      class="flex items-center gap-2"
    >
      <span class="min-w-0 flex-1 break-all"
        >{{ item.name }} · {{ item.address }} · {{ item.key || "No key" }}</span
      >
      <AppButton size="xs" :disabled="busy" @click="editing = { ...item }"
        >Edit</AppButton
      >
      <AppButton size="xs" :disabled="busy" @click="save(item.id)"
        >Remove</AppButton
      >
    </div>
    <form v-if="editing" @submit.prevent="save(editing.id, editing)">
      <fieldset :disabled="busy" class="grid gap-2 sm:grid-cols-2">
        <input
          v-model.trim="editing.name"
          aria-label="Connection name"
          placeholder="Connection name"
          required
          maxlength="128"
        />
        <select
          v-model="editing.provider"
          aria-label="Provider"
          @change="
            editing.address =
              providers.find((p) => p.value === editing?.provider)?.baseURL ||
              '';
            editing.key = '';
          "
        >
          <option v-for="p in providers" :key="p.value" :value="p.value">
            {{ p.label }}
          </option>
        </select>
        <input
          v-model.trim="editing.address"
          type="url"
          aria-label="Endpoint"
          placeholder="Endpoint URL"
          required
        />
        <select v-model="editing.key" aria-label="API key secret">
          <option value="">No key</option>
          <option v-for="secret in secrets" :key="secret.name">
            {{ secret.name }}
          </option>
        </select>
        <AppButton type="submit" size="sm">Save connection</AppButton>
        <AppButton type="button" size="sm" @click="editing = undefined"
          >Cancel</AppButton
        >
      </fieldset>
    </form>
    <AppButton v-else-if="state" size="sm" @click="newConnection"
      >Add connection</AppButton
    >
    <p v-if="error" role="alert">
      {{ error }} <button @click="load">Reload</button>
    </p>
  </section>
  <select
    v-else-if="state?.connections?.length"
    aria-label="Saved connection"
    @change="choose"
  >
    <option value="">Use saved connection…</option>
    <option v-for="item in state.connections" :key="item.id" :value="item.id">
      {{ item.name }} · {{ item.address }}
    </option>
  </select>
</template>
<style scoped>
input,
select {
  width: 100%;
  padding: 0.5rem;
  border: 1px solid currentColor;
  border-radius: 0.375rem;
  background: inherit;
}
</style>
