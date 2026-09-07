<script setup lang="ts">
import { ref, onMounted } from "vue";
import KeyValueSecretEditor from "./KeyValueSecretEditor.vue";
import {
  listMCPServers,
  createMCPServer,
  updateMCPServer,
  deleteMCPServer,
  validateMCPServer,
  stripUnchangedSecrets,
} from "@/api/mcp";
import type { MCPServer, CreateMCPServerRequest } from "@/types/mcp";

type Draft = CreateMCPServerRequest & {
  env: Record<string, string>;
  headers: Record<string, string>;
};

type ValidationResult = { ok: boolean; error?: string; toolCount: number };

// OAuth is delegated upward: the desktop host needs its own browser-opening
// path, which the settings view already owns.
const emit = defineEmits<{ connect: [server: MCPServer] }>();

const servers = ref<MCPServer[]>([]);
const loading = ref(false);
const error = ref("");
const draft = ref<Draft | null>(null);
const editingName = ref<string | null>(null);
const validation = ref<ValidationResult | null>(null);
const validating = ref(false);
const saving = ref(false);

// Transport is explicit state rather than derived from the URL, so a new draft
// can switch to Remote before any URL has been typed.
const transport = ref<"local" | "remote">("local");

const message = (e: unknown, fallback: string) => {
  if (typeof e === "object" && e !== null) {
    const response = (e as { response?: { data?: unknown } }).response;
    const data = response?.data;
    if (typeof data === "string" && data.trim()) return data.trim();
    if (e instanceof Error && e.message) return e.message;
  }
  return fallback;
};

async function refresh() {
  loading.value = true;
  error.value = "";
  try {
    servers.value = await listMCPServers();
  } catch (e) {
    error.value = message(e, "Failed to load MCP servers");
  } finally {
    loading.value = false;
  }
}

onMounted(refresh);

function emptyDraft(): Draft {
  return { name: "", command: "", args: [], env: {}, headers: {} };
}

function startCreate() {
  editingName.value = null;
  validation.value = null;
  transport.value = "local";
  draft.value = emptyDraft();
}

function startEdit(server: MCPServer) {
  editingName.value = server.name;
  validation.value = null;
  transport.value = server.url ? "remote" : "local";
  draft.value = {
    name: server.name,
    command: server.command || "",
    args: [...(server.args || [])],
    env: { ...(server.env || {}) },
    envSecretKeys: server.envSecretKeys,
    url: server.url || "",
    headers: { ...(server.headers || {}) },
    headerSecretKeys: server.headerSecretKeys,
    oauthClientId: server.oauthClientId,
    origin: server.origin,
    keepAliveSeconds: server.keepAliveSeconds,
    disabled: server.disabled,
  };
}

function cancel() {
  draft.value = null;
  editingName.value = null;
  validation.value = null;
}

function useLocalTransport() {
  transport.value = "local";
  if (draft.value) draft.value.url = "";
}

function useRemoteTransport() {
  transport.value = "remote";
  if (draft.value) {
    draft.value.command = "";
    draft.value.args = [];
  }
}

function setArgs(value: string) {
  if (!draft.value) return;
  // Keep empty lines while editing so the textarea's controlled value does
  // not erase the newline just entered. Blank arguments are removed when the
  // request payload is built below.
  draft.value.args = value.split("\n");
}

// Masked secrets are omitted so the server preserves the stored value. Fields
// belonging to the unselected transport are cleared so switching Local/Remote
// cannot submit a stale command alongside a URL.
function payload(): CreateMCPServerRequest {
  const current = draft.value!;
  const base: CreateMCPServerRequest = {
    ...current,
    args: (current.args || []).map((arg) => arg.trim()).filter(Boolean),
    env: stripUnchangedSecrets(current.env, current.envSecretKeys || []),
    headers: stripUnchangedSecrets(
      current.headers,
      current.headerSecretKeys || [],
    ),
  };
  if (transport.value === "local") {
    return { ...base, url: "" };
  }
  return { ...base, command: "", args: [] };
}

async function validate() {
  validating.value = true;
  try {
    validation.value = await validateMCPServer(payload());
  } catch (e) {
    validation.value = {
      ok: false,
      error: message(e, "Validation failed"),
      toolCount: 0,
    };
  } finally {
    validating.value = false;
  }
}

async function save() {
  if (!draft.value) return;
  error.value = "";
  saving.value = true;
  try {
    if (editingName.value) {
      await updateMCPServer(editingName.value, payload());
    } else {
      await createMCPServer(payload());
    }
    cancel();
    await refresh();
  } catch (e) {
    error.value = message(e, "Failed to save MCP server");
  } finally {
    saving.value = false;
  }
}

// Flip a server on or off without reopening the editor, so an endpoint that is
// temporarily down can be parked instead of deleted and retyped later.
async function toggleDisabled(server: MCPServer) {
  error.value = "";
  if (server.source === "config") {
    error.value =
      "This server is defined in config; set disabled there instead.";
    return;
  }
  const disabled = !server.disabled;
  // Snapshot a copy so rollback cannot share the live reactive array.
  const previous = servers.value.slice();
  servers.value = servers.value.map((entry) =>
    entry.name === server.name
      ? { ...entry, disabled, status: disabled ? "disabled" : "connected" }
      : entry,
  );
  try {
    // PUT replaces the record, so resend the whole row with only `disabled`
    // changed. The list response omits secret values entirely rather than
    // masking them, and the API folds stored secrets back into any key it does
    // not receive, so round-tripping the row cannot erase them.
    await updateMCPServer(server.name, {
      name: server.name,
      command: server.command,
      args: server.args,
      env: server.env,
      envSecretKeys: server.envSecretKeys,
      url: server.url,
      headers: server.headers,
      headerSecretKeys: server.headerSecretKeys,
      origin: server.origin,
      protocolVersion: server.protocolVersion,
      keepAliveSeconds: server.keepAliveSeconds,
      oauthClientId: server.oauthClientId,
      disabled,
    });
  } catch (e) {
    servers.value = previous;
    error.value = message(e, "Failed to update MCP server");
    return;
  }
  await refresh();
}

async function removeServer(server: MCPServer) {
  error.value = "";
  if (server.source === "config") {
    error.value =
      "This server is defined in config and cannot be deleted from the UI.";
    return;
  }
  // Snapshot a copy so rollback cannot share the live reactive array.
  const previous = servers.value.slice();
  const remaining = previous.filter((entry) => entry.name !== server.name);
  // Optimistic removal: the list must update before the network round-trip.
  servers.value = remaining;
  if (editingName.value === server.name) cancel();
  try {
    await deleteMCPServer(server.name);
  } catch (e) {
    // Only restore when the DELETE itself failed. A successful delete must
    // not be undone by a later refresh/network glitch (that was leaving a
    // ghost row until app restart).
    servers.value = previous;
    error.value = message(e, "Failed to remove MCP server");
    return;
  }
  // Delete is committed. Reload for a consistent view, but never resurrect
  // the row on a reload failure — keep the optimistic list instead.
  try {
    servers.value = await listMCPServers();
  } catch (e) {
    error.value = message(e, "Removed, but failed to reload MCP servers");
  }
}

// Exposed so the settings view can reload the list once an OAuth flow it owns
// completes outside this component.
defineExpose({ refresh });
</script>

<template>
  <section class="flex flex-col gap-4">
    <header class="flex items-center justify-between gap-2">
      <div class="flex flex-col gap-1">
        <h3 class="font-mono text-[13px] uppercase tracking-[0.08em]">
          MCP Servers
        </h3>
        <p class="text-[11px] text-faint-foreground">
          Secrets are encrypted at rest and never sent back to this screen.
        </p>
      </div>
      <button
        type="button"
        data-test="add-server"
        class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
        @click="startCreate"
      >
        Add server
      </button>
    </header>

    <p v-if="error" data-test="error" class="text-[12px] text-red-400">
      {{ error }}
    </p>
    <p v-if="loading" class="text-[12px] text-faint-foreground">Loading…</p>

    <ul v-if="servers.length" class="flex flex-col gap-2">
      <li
        v-for="server in servers"
        :key="server.name"
        class="rounded-sm border border-border p-3"
        :data-test="`server-${server.name}`"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-col gap-1">
            <span class="font-mono text-[12px]">{{ server.name }}</span>
            <span class="font-mono text-[11px] text-faint-foreground">
              {{ server.url || server.command }}
            </span>
            <span
              v-if="server.envSecretKeys?.length"
              class="font-mono text-[11px] text-faint-foreground"
            >
              secrets: {{ server.envSecretKeys.join(", ") }}
            </span>
          </div>
          <div class="flex items-center gap-2">
            <span class="font-mono text-[11px]">{{ server.status }}</span>
            <button
              type="button"
              class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
              :data-test="`toggle-${server.name}`"
              :disabled="server.source === 'config'"
              :title="
                server.source === 'config'
                  ? 'Defined in config; set disabled there instead'
                  : server.disabled
                    ? 'Connect this server again'
                    : 'Keep the configuration but stop connecting to this server'
              "
              @click.stop.prevent="toggleDisabled(server)"
            >
              {{ server.disabled ? "Enable" : "Disable" }}
            </button>
            <button
              v-if="
                server.url &&
                !server.disabled &&
                (server.oauthConfigured || server.status === 'needs_auth')
              "
              type="button"
              class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
              :data-test="`connect-${server.name}`"
              @click="emit('connect', server)"
            >
              {{ server.hasToken ? "Reauthenticate" : "Authorize" }}
            </button>
            <button
              type="button"
              class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
              :data-test="`edit-${server.name}`"
              @click="startEdit(server)"
            >
              Edit
            </button>
            <button
              type="button"
              class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
              :data-test="`remove-${server.name}`"
              :title="
                server.source === 'config'
                  ? 'Defined in config; remove it from the config file instead'
                  : 'Delete this MCP server'
              "
              @click.stop.prevent="removeServer(server)"
            >
              Delete
            </button>
          </div>
        </div>
      </li>
    </ul>
    <p
      v-else-if="!loading"
      class="text-[12px] text-faint-foreground"
      data-test="empty"
    >
      No MCP servers configured yet.
    </p>

    <div
      v-if="draft"
      data-test="editor"
      class="flex flex-col gap-3 rounded-sm border border-border p-3"
    >
      <input
        v-model="draft.name"
        data-test="name"
        placeholder="server name"
        aria-label="Server name"
        class="rounded-sm border border-border bg-surface-muted px-2 py-1 font-mono text-[12px]"
      />

      <div class="flex gap-4 font-mono text-[11px]">
        <label class="flex items-center gap-1">
          <input
            type="radio"
            data-test="transport-local"
            :checked="transport === 'local'"
            @change="useLocalTransport"
          />
          Local (stdio)
        </label>
        <label class="flex items-center gap-1">
          <input
            type="radio"
            data-test="transport-remote"
            :checked="transport === 'remote'"
            @change="useRemoteTransport"
          />
          Remote (HTTP)
        </label>
      </div>

      <template v-if="transport === 'local'">
        <input
          v-model="draft.command"
          data-test="command"
          placeholder="command (e.g. docker, npx)"
          aria-label="Command"
          class="rounded-sm border border-border bg-surface-muted px-2 py-1 font-mono text-[12px]"
        />
        <textarea
          :value="(draft.args || []).join('\n')"
          data-test="args"
          rows="4"
          placeholder="one argument per line"
          aria-label="Arguments"
          class="rounded-sm border border-border bg-surface-muted px-2 py-1 font-mono text-[12px]"
          @input="setArgs(($event.target as HTMLTextAreaElement).value)"
        />
        <KeyValueSecretEditor
          v-model="draft.env"
          :secret-keys="draft.envSecretKeys"
          label="Environment variables"
          hint="Names containing key, token, secret, password, or auth are stored encrypted."
        />
      </template>

      <template v-else>
        <input
          v-model="draft.url"
          data-test="url"
          placeholder="https://example.com/mcp"
          aria-label="Server URL"
          class="rounded-sm border border-border bg-surface-muted px-2 py-1 font-mono text-[12px]"
        />
        <input
          v-model="draft.oauthClientId"
          data-test="oauth-client-id"
          placeholder="OAuth client ID (optional)"
          aria-label="OAuth client ID"
          class="rounded-sm border border-border bg-surface-muted px-2 py-1 font-mono text-[12px]"
        />
        <KeyValueSecretEditor
          v-model="draft.headers"
          :secret-keys="draft.headerSecretKeys"
          label="Headers"
          key-placeholder="Header-Name"
        />
      </template>

      <div class="flex flex-wrap items-center gap-2">
        <button
          type="button"
          data-test="validate"
          class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
          :disabled="validating"
          @click="validate"
        >
          {{ validating ? "Testing…" : "Test connection" }}
        </button>
        <span
          v-if="validation"
          data-test="validation-result"
          class="font-mono text-[11px]"
          :class="validation.ok ? 'text-green-400' : 'text-red-400'"
        >
          {{
            validation.ok
              ? `OK — ${validation.toolCount} tools`
              : validation.error
          }}
        </span>
      </div>

      <div class="flex gap-2">
        <button
          type="button"
          data-test="save"
          class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
          :disabled="saving"
          @click="save"
        >
          {{ saving ? "Saving…" : "Save" }}
        </button>
        <button
          type="button"
          data-test="cancel"
          class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
          @click="cancel"
        >
          Cancel
        </button>
      </div>
    </div>
  </section>
</template>
