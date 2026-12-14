<script setup lang="ts">
import { ref, onMounted, onScopeDispose, watch } from "vue";
import { isDesktop, MCPPrograms } from "@/lib/native";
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

const desktop = isDesktop();
const picking = ref(false);
let probe: AbortController | undefined;
let disposed = false;

function stopProbe() {
  probe?.abort();
  probe = undefined;
  validating.value = false;
  validation.value = null;
}
watch(draft, stopProbe, { deep: true, flush: "sync" });
onScopeDispose(() => {
  disposed = true;
  stopProbe();
});

async function chooseProgram() {
  const target = draft.value;
  if (!target || picking.value || saving.value) return;
  const previous = target.command;
  picking.value = true;
  error.value = "";
  try {
    const path = await MCPPrograms.Choose();
    if (
      !disposed &&
      draft.value === target &&
      transport.value === "local" &&
      target.command === previous &&
      path
    )
      target.command = path;
  } catch {
    if (!disposed && draft.value === target)
      error.value = "Choose one executable program, or enter its full path.";
  } finally {
    picking.value = false;
  }
}

const message = (e: unknown, fallback: string) => {
  const status = (e as { response?: { status?: number } } | null)?.response
    ?.status;
  if (status === 409)
    return "Use a new connection name for a different program, arguments or address. Saved credentials stay with the original connection.";
  if (status === 400)
    return "Check the connection name and select a program or a server URL.";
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
  if (saving.value) return;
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
  // Omission preserves a stored key. An explicit empty value removes it.
  const original = servers.value.find(
    (server) => server.name === editingName.value,
  );
  for (const key of Object.keys(original?.env ?? {})) {
    if (base.env && !Object.hasOwn(current.env, key)) base.env[key] = "";
  }
  if (transport.value === "local") {
    return { ...base, url: "" };
  }
  return { ...base, command: "", args: [] };
}

async function validate() {
  if (!draft.value || saving.value || picking.value) return;
  stopProbe();
  error.value = "";
  const request = new AbortController();
  probe = request;
  validating.value = true;
  try {
    const result = await validateMCPServer(payload(), request.signal);
    if (probe !== request) return;
    validation.value = result.ok
      ? result
      : {
          ok: false,
          toolCount: 0,
          error:
            transport.value === "local"
              ? "Check the program, its arguments and permissions."
              : "Check the address, connection and credentials.",
        };
  } catch (e) {
    if (probe === request)
      validation.value = {
        ok: false,
        toolCount: 0,
        error: message(
          e,
          "Connection test failed. Check the server and try again.",
        ),
      };
  } finally {
    if (probe === request) {
      probe = undefined;
      validating.value = false;
    }
  }
}

async function save() {
  if (!draft.value || saving.value || picking.value || validating.value) return;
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
      "This legacy configuration is read-only. Add a new server to manage it here.";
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
    error.value = "This legacy configuration is read-only.";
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
        :disabled="saving"
        class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
        @click="startCreate"
      >
        Add server
      </button>
    </header>

    <p
      v-if="error"
      data-test="error"
      role="alert"
      class="text-[12px] text-red-400"
    >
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
                  ? 'Read-only legacy configuration'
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
                  ? 'Read-only legacy configuration'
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

    <fieldset
      v-if="draft"
      :disabled="saving"
      data-test="editor"
      class="flex flex-col gap-3 rounded-sm border border-border p-3"
    >
      <input
        v-model="draft.name"
        :readonly="!!editingName"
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
          placeholder="Program name or full path"
          aria-label="Command"
          class="rounded-sm border border-border bg-surface-muted px-2 py-1 font-mono text-[12px]"
        />
        <button
          v-if="desktop"
          type="button"
          data-test="choose-program"
          class="justify-self-start rounded border border-border px-3 py-1 text-sm"
          :disabled="picking || validating || saving"
          @click="chooseProgram"
        >
          Choose program…
        </button>
        <p class="text-xs text-subtle-foreground">
          Testing or saving can run this program with the arguments and
          environment below. Choose a program you trust.
        </p>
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
          confidential
          key-placeholder="Header-Name"
        />
      </template>

      <div class="flex flex-wrap items-center gap-2">
        <button
          type="button"
          data-test="validate"
          class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
          :disabled="picking || saving || validating"
          @click="validate"
        >
          {{ validating ? "Testing…" : "Test connection" }}
        </button>
        <button v-if="validating" type="button" @click="stopProbe">
          Stop test
        </button>
        <span
          v-if="validation"
          data-test="validation-result"
          role="status"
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
          :disabled="saving || picking || validating"
          @click="save"
        >
          {{ saving ? "Saving…" : "Save" }}
        </button>
        <button
          type="button"
          data-test="cancel"
          :disabled="saving"
          class="rounded-sm border border-border px-2 py-1 font-mono text-[11px]"
          @click="cancel"
        >
          Cancel
        </button>
      </div>
    </fieldset>
  </section>
</template>
