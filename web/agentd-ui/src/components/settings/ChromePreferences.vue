<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { apiClient } from "@/api/clientCore";
import { confirmDialog } from "@/composables/dialogs";

type Policy = {
  enabled: boolean;
  restricted: boolean;
  origins: string[];
  drafts: boolean;
};
type Status = { revision: number; active: Policy; next: Policy };
const emit = defineEmits<{ saved: [previous: number, revision: number] }>();
const lifetime = new AbortController();
const state = ref<Status>();
const enabled = ref(false);
const restricted = ref(false);
const drafts = ref(false);
const entries = ref("");
const busy = ref(false);
const failed = ref("");
const saved = ref(false);
const origins = computed(() =>
  entries.value
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean),
);
function hydrate(data: Status) {
  state.value = data;
  enabled.value = data.next.enabled;
  restricted.value = data.next.restricted;
  drafts.value = data.next.drafts;
  entries.value = data.next.origins.join("\n");
}
async function load() {
  if (busy.value) return;
  busy.value = true;
  failed.value = "";
  saved.value = false;
  try {
    const { data } = await apiClient.get<Status>("/settings/chrome", {
      signal: lifetime.signal,
    });
    if (!lifetime.signal.aborted) hydrate(data);
  } catch {
    failed.value = "Could not read Chrome settings. Reload before editing.";
  } finally {
    busy.value = false;
  }
}
onMounted(load);
onBeforeUnmount(() => lifetime.abort());
async function save() {
  const prior = state.value;
  if (!prior || busy.value) return;
  const next: Policy = {
    enabled: enabled.value,
    restricted: restricted.value,
    origins: restricted.value ? origins.value : [],
    drafts: enabled.value && drafts.value,
  };
  saved.value = false;
  if (next.restricted && !next.origins.length) {
    failed.value =
      "Add at least one HTTPS site or explicitly remove the site limit.";
    return;
  }
  busy.value = true;
  failed.value = "";
  try {
    const expands =
      prior.next.restricted &&
      (!next.restricted ||
        next.origins.some((site) => !prior.next.origins.includes(site)));
    if (
      expands ||
      (!prior.next.enabled && next.enabled) ||
      (!prior.next.drafts && next.drafts)
    ) {
      const text = next.restricted
        ? "Only the listed sites can pair."
        : "The Chrome popup will allow a single site or read-only research across HTTPS sites.";
      const ok = await confirmDialog(
        text +
          " Pairing and approval in each chat are still required." +
          (next.drafts ? " Sites may autosave approved draft edits." : ""),
        {
          title: "Change Chrome access on next launch?",
          confirmLabel: "Save access",
        },
      );
      if (!ok || lifetime.signal.aborted) return;
    }
    const { data } = await apiClient.put<Status>(
      "/settings/chrome",
      { revision: prior.revision, next },
      { signal: lifetime.signal },
    );
    if (lifetime.signal.aborted) return;
    hydrate(data);
    saved.value = true;
    emit("saved", prior.revision, data.revision);
  } catch (e) {
    const status = (e as { response?: { status?: number } })?.response?.status;
    failed.value =
      status === 409
        ? "Settings changed elsewhere. Reload Chrome settings before retrying."
        : status === 400
          ? "Use unique HTTPS sites without paths, ports, wildcards or private addresses."
          : "Could not save Chrome settings. Check storage and retry.";
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section class="max-w-xl space-y-3 text-sm" aria-labelledby="chrome-next">
    <h3 id="chrome-next" class="font-semibold">
      Chrome pairing on next launch
    </h3>
    <p v-if="state" class="text-subtle-foreground">
      Pairing is {{ state.active.enabled ? "enabled" : "disabled" }} for this
      launch. Quit and reopen Manifold to apply changes. To stop current access,
      disconnect Chrome or pause browser access.
    </p>
    <p v-if="failed" role="alert">{{ failed }}</p>
    <p v-if="busy" role="status">Checking Chrome preferences…</p>
    <fieldset v-if="state" class="space-y-3" :disabled="busy">
      <label class="flex items-center gap-2"
        ><input v-model="enabled" type="checkbox" /> Enable Chrome
        pairing</label
      >
      <label class="flex items-center gap-2"
        ><input v-model="restricted" type="checkbox" /> Limit pairing to listed
        HTTPS sites</label
      >
      <label v-if="restricted" class="block space-y-1">
        <span>Allowed sites, one per line</span>
        <textarea
          v-model="entries"
          aria-label="Allowed Chrome sites"
          rows="3"
          maxlength="17000"
          placeholder="https://docs.example.org"
          spellcheck="false"
          class="block w-full rounded border border-border bg-surface p-2 font-mono text-sm"
        ></textarea>
        <span class="text-xs text-subtle-foreground"
          >Up to 64 exact HTTPS sites. This disables pairing across all
          websites.</span
        >
      </label>
      <p v-else class="text-xs text-subtle-foreground">
        Choose the current site or read-only research across HTTPS sites when
        pairing.
      </p>
      <label v-if="enabled" class="flex items-center gap-2"
        ><input v-model="drafts" type="checkbox" /> Allow individually reviewed
        draft edits on a single site</label
      >
      <button
        type="button"
        class="rounded bg-accent px-3 py-2 font-semibold text-accent-foreground"
        @click="save"
      >
        Save for next launch
      </button>
    </fieldset>
    <button
      v-if="failed"
      type="button"
      class="underline"
      :disabled="busy"
      @click="load"
    >
      Reload Chrome settings
    </button>
    <p v-if="saved" role="status">
      Saved for next launch. No browser access was granted.
    </p>
  </section>
</template>
