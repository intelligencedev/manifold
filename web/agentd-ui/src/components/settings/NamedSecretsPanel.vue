<script setup lang="ts">
import { onMounted, ref } from "vue";
import {
  createNamedSecret,
  deleteNamedSecret,
  listNamedSecrets,
  updateNamedSecret,
  type NamedSecret,
} from "@/api/secrets";
import { alertDialog, confirmDialog } from "@/composables/dialogs";

const secrets = ref<NamedSecret[]>([]);
const loading = ref(false);
const error = ref("");
const saving = ref(false);

const draftName = ref("");
const draftDescription = ref("");
const draftValue = ref("");
const editingName = ref<string | null>(null);
const editDescription = ref("");
const editValue = ref("");

async function refresh() {
  loading.value = true;
  error.value = "";
  try {
    secrets.value = await listNamedSecrets();
  } catch (e: any) {
    error.value =
      e?.response?.data?.error ||
      e?.response?.data ||
      e?.message ||
      "Failed to load secrets.";
  } finally {
    loading.value = false;
  }
}

async function createSecret() {
  const name = draftName.value.trim();
  const value = draftValue.value.trim();
  if (!name || !value) {
    await alertDialog("Name and value are required.");
    return;
  }
  saving.value = true;
  try {
    await createNamedSecret({
      name,
      description: draftDescription.value.trim(),
      value,
    });
    draftName.value = "";
    draftDescription.value = "";
    draftValue.value = "";
    await refresh();
  } catch (e: any) {
    await alertDialog(
      e?.response?.data || e?.message || "Failed to create secret.",
    );
  } finally {
    saving.value = false;
  }
}

function startEdit(secret: NamedSecret) {
  editingName.value = secret.name;
  editDescription.value = secret.description || "";
  editValue.value = "";
}

function cancelEdit() {
  editingName.value = null;
  editDescription.value = "";
  editValue.value = "";
}

async function saveEdit(name: string) {
  saving.value = true;
  try {
    await updateNamedSecret(name, {
      name,
      description: editDescription.value.trim(),
      value: editValue.value.trim() || undefined,
    });
    cancelEdit();
    await refresh();
  } catch (e: any) {
    await alertDialog(
      e?.response?.data || e?.message || "Failed to update secret.",
    );
  } finally {
    saving.value = false;
  }
}

async function removeSecret(name: string) {
  const ok = await confirmDialog(
    `Delete secret “${name}”? Specialists that reference it will stop authenticating until reconfigured.`,
  );
  if (!ok) return;
  saving.value = true;
  try {
    await deleteNamedSecret(name);
    if (editingName.value === name) cancelEdit();
    await refresh();
  } catch (e: any) {
    await alertDialog(
      e?.response?.data || e?.message || "Failed to delete secret.",
    );
  } finally {
    saving.value = false;
  }
}

onMounted(() => {
  void refresh();
});

defineExpose({ refresh });
</script>

<template>
  <div class="space-y-4" data-test="named-secrets-panel">
    <p class="text-sm text-subtle-foreground">
      Store API keys and other credentials by name. Specialists reference these
      secrets instead of holding raw keys. Values are encrypted at rest and
      never shown again after save.
    </p>

    <div
      v-if="error"
      class="rounded border border-danger/60 bg-danger/10 p-3 text-sm text-danger-foreground"
    >
      {{ error }}
    </div>
    <div v-if="loading" class="text-sm text-subtle-foreground">
      Loading secrets…
    </div>

    <section
      class="space-y-3 rounded-lg border border-border/70 bg-surface-muted/30 p-4"
    >
      <h3 class="text-sm font-semibold text-foreground">Add secret</h3>
      <div class="grid gap-3 md:grid-cols-2">
        <div class="space-y-1">
          <label
            for="secret-name"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >Name</label
          >
          <input
            id="secret-name"
            v-model.trim="draftName"
            class="w-full rounded border border-border/70 bg-surface px-3 py-2 text-sm"
            placeholder="openai-prod"
            autocomplete="off"
          />
        </div>
        <div class="space-y-1">
          <label
            for="secret-description"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >Description</label
          >
          <input
            id="secret-description"
            v-model.trim="draftDescription"
            class="w-full rounded border border-border/70 bg-surface px-3 py-2 text-sm"
            placeholder="Optional"
          />
        </div>
      </div>
      <div class="space-y-1">
        <label
          for="secret-value"
          class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
          >Value</label
        >
        <input
          id="secret-value"
          v-model="draftValue"
          type="password"
          class="w-full rounded border border-border/70 bg-surface px-3 py-2 font-mono text-sm"
          autocomplete="new-password"
          placeholder="sk-…"
        />
      </div>
      <button
        type="button"
        class="rounded bg-accent px-3 py-2 text-xs font-semibold text-accent-foreground hover:bg-accent/90 disabled:opacity-60"
        :disabled="saving"
        @click="createSecret"
      >
        {{ saving ? "Saving…" : "Add secret" }}
      </button>
    </section>

    <section class="space-y-2">
      <h3 class="text-sm font-semibold text-foreground">Configured secrets</h3>
      <div
        v-if="!loading && secrets.length === 0"
        class="rounded border border-border/60 bg-surface-muted/20 p-4 text-sm text-subtle-foreground"
      >
        No secrets yet. Add one above, then select it on a specialist.
      </div>
      <div
        v-for="secret in secrets"
        :key="secret.name"
        class="rounded border border-border/60 bg-surface p-4"
      >
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="min-w-0">
            <p class="font-mono text-sm font-semibold text-foreground">
              {{ secret.name }}
            </p>
            <p class="text-xs text-subtle-foreground">
              {{ secret.description || "No description" }}
              <span v-if="secret.hasValue"> · value configured</span>
            </p>
          </div>
          <div class="flex gap-2">
            <button
              type="button"
              class="rounded border border-border/70 px-2 py-1 text-xs hover:border-border"
              @click="startEdit(secret)"
            >
              Edit
            </button>
            <button
              type="button"
              class="rounded border border-danger/50 px-2 py-1 text-xs text-danger hover:bg-danger/10"
              @click="removeSecret(secret.name)"
            >
              Delete
            </button>
          </div>
        </div>
        <div
          v-if="editingName === secret.name"
          class="mt-3 space-y-3 border-t border-border/50 pt-3"
        >
          <div class="space-y-1">
            <label
              class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
              >Description</label
            >
            <input
              v-model.trim="editDescription"
              class="w-full rounded border border-border/70 bg-surface-muted/40 px-3 py-2 text-sm"
            />
          </div>
          <div class="space-y-1">
            <label
              class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
              >New value</label
            >
            <input
              v-model="editValue"
              type="password"
              class="w-full rounded border border-border/70 bg-surface-muted/40 px-3 py-2 font-mono text-sm"
              autocomplete="new-password"
              placeholder="Leave blank to keep current value"
            />
          </div>
          <div class="flex gap-2">
            <button
              type="button"
              class="rounded border border-border/70 px-2 py-1 text-xs"
              @click="cancelEdit"
            >
              Cancel
            </button>
            <button
              type="button"
              class="rounded bg-accent px-2 py-1 text-xs font-semibold text-accent-foreground disabled:opacity-60"
              :disabled="saving"
              @click="saveEdit(secret.name)"
            >
              Save
            </button>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>
