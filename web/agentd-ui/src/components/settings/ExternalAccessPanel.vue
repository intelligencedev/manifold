<template>
  <section class="space-y-6" aria-label="External Access">
    <div class="rounded-lg border border-border bg-surface p-4 space-y-4">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h3 class="text-sm font-semibold text-foreground">
            Local API &amp; MCP Server
          </h3>
          <p class="mt-0.5 text-xs text-muted-foreground">
            Opt-in loopback gateway (<code class="font-mono">127.0.0.1</code>)
            for external AI harnesses and scripts. Off by default; requires
            scoped bearer tokens.
          </p>
        </div>
        <div class="flex items-center gap-2">
          <button
            v-if="status?.enabled"
            type="button"
            class="rounded border border-warning/60 bg-warning/10 px-2.5 py-1 text-xs font-medium text-warning transition hover:bg-warning/20 disabled:opacity-50"
            :disabled="saving"
            @click="togglePause"
          >
            {{ status.paused ? "Resume access" : "Pause all" }}
          </button>
          <label class="inline-flex cursor-pointer items-center gap-2 text-xs font-medium text-foreground">
            <input
              v-model="enabledDraft"
              type="checkbox"
              class="h-4 w-4 rounded border-border accent-accent"
              :disabled="saving || loading"
              @change="applySettings"
            />
            Allow external applications
          </label>
        </div>
      </div>

      <div class="flex flex-wrap items-end gap-3">
        <label class="flex flex-col gap-1 text-xs text-subtle-foreground">
          <span>Loopback port (127.0.0.1)</span>
          <input
            v-model.number="portDraft"
            type="number"
            min="1024"
            max="65535"
            class="w-36 rounded border border-border bg-input px-2.5 py-1.5 font-mono text-xs text-foreground"
            :disabled="saving || loading"
          />
        </label>
        <button
          type="button"
          class="rounded border border-border bg-surface-muted px-3 py-1.5 text-xs font-medium text-foreground transition hover:bg-input disabled:opacity-50"
          :disabled="saving || loading || portDraft === status?.port"
          @click="applySettings"
        >
          Apply port
        </button>

        <div class="ml-auto flex items-center gap-2 text-xs">
          <span
            class="inline-block h-2 w-2 rounded-full"
            :class="
              status?.listening
                ? 'bg-success'
                : status?.paused
                  ? 'bg-warning'
                  : 'bg-muted-foreground/50'
            "
            aria-hidden="true"
          ></span>
          <span class="text-foreground">
            {{
              status?.listening
                ? `Listening on ${status.listen_addr}`
                : status?.paused
                  ? "Paused"
                  : "Disabled"
            }}
          </span>
        </div>
      </div>

      <p
        v-if="status?.auto_disabled"
        role="alert"
        class="rounded border border-warning/50 bg-warning/10 px-3 py-2 text-xs text-warning"
      >
        External access was automatically disabled after a database restore or
        rollback. Re-enable to reauthorize against the current database.
      </p>
      <p
        v-if="errorMessage || status?.last_error"
        role="alert"
        class="rounded border border-danger/50 bg-danger/10 px-3 py-2 text-xs text-danger"
      >
        {{ errorMessage || status?.last_error }}
      </p>

      <div
        v-if="status?.listening"
        class="grid gap-2 rounded border border-border/70 bg-surface-muted/30 p-3 text-xs"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="text-subtle-foreground">HTTP API</span>
          <div class="flex items-center gap-2">
            <code class="font-mono text-foreground">{{ status.http_base_url }}</code>
            <button
              type="button"
              class="rounded border border-border px-2 py-0.5 text-[11px] text-muted-foreground hover:text-foreground"
              @click="copyValue('http', status.http_base_url || '')"
            >
              {{ copiedKey === "http" ? "Copied" : "Copy" }}
            </button>
          </div>
        </div>
        <div class="flex items-center justify-between gap-2">
          <span class="text-subtle-foreground">MCP Server (Streamable HTTP)</span>
          <div class="flex items-center gap-2">
            <code class="font-mono text-foreground">{{ status.mcp_endpoint }}</code>
            <button
              type="button"
              class="rounded border border-border px-2 py-0.5 text-[11px] text-muted-foreground hover:text-foreground"
              @click="copyValue('mcp', status.mcp_endpoint || '')"
            >
              {{ copiedKey === "mcp" ? "Copied" : "Copy" }}
            </button>
          </div>
        </div>
        <div class="flex items-center justify-between gap-2">
          <span class="text-subtle-foreground">OpenAPI 3.1.1</span>
          <div class="flex items-center gap-2">
            <code class="font-mono text-foreground">{{ status.openapi_url }}</code>
            <button
              type="button"
              class="rounded border border-border px-2 py-0.5 text-[11px] text-muted-foreground hover:text-foreground"
              @click="copyValue('openapi', status.openapi_url || '')"
            >
              {{ copiedKey === "openapi" ? "Copied" : "Copy" }}
            </button>
          </div>
        </div>
        <div class="border-t border-border/50 pt-2 space-y-2">
          <div class="flex items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <span class="font-medium text-foreground">MCP Client Config</span>
              <button
                type="button"
                class="rounded border px-2 py-0.5 text-[11px]"
                :class="
                  snippetMode === 'http'
                    ? 'border-accent bg-accent/15 text-foreground'
                    : 'border-border text-muted-foreground hover:text-foreground'
                "
                @click="snippetMode = 'http'"
              >
                Streamable HTTP
              </button>
              <button
                type="button"
                class="rounded border px-2 py-0.5 text-[11px]"
                :class="
                  snippetMode === 'stdio'
                    ? 'border-accent bg-accent/15 text-foreground'
                    : 'border-border text-muted-foreground hover:text-foreground'
                "
                @click="snippetMode = 'stdio'"
              >
                Stdio Bridge
              </button>
            </div>
            <button
              type="button"
              class="rounded border border-border px-2 py-0.5 text-[11px] text-muted-foreground hover:text-foreground"
              @click="copyValue('snippet', activeSnippet)"
            >
              {{ copiedKey === "snippet" ? "Copied" : "Copy JSON" }}
            </button>
          </div>
          <pre
            data-testid="mcp-client-snippet"
            class="overflow-x-auto rounded bg-surface p-2 font-mono text-[11px] text-subtle-foreground"
          ><code>{{ activeSnippet }}</code></pre>
        </div>
      </div>
    </div>

    <!-- Pending & Recent Desktop Approvals -->
    <div class="rounded-lg border border-border bg-surface p-4 space-y-3">
      <div class="flex items-center justify-between gap-2">
        <div>
          <h3 class="text-sm font-semibold text-foreground">
            Approval Requests
            <span
              v-if="pendingApprovalCount > 0"
              class="ml-1.5 rounded bg-warning/20 px-1.5 py-0.5 text-[11px] font-medium text-warning"
            >
              {{ pendingApprovalCount }} pending
            </span>
          </h3>
          <p class="text-xs text-muted-foreground">
            High-impact external operations (secrets, MCP servers, project mounts,
            deletes, sandbox changes, relaunch) pause here for your explicit
            confirmation.
          </p>
        </div>
        <button
          type="button"
          class="rounded border border-border bg-surface-muted px-2.5 py-1 text-xs text-foreground hover:bg-input"
          @click="refreshApprovals"
        >
          Refresh
        </button>
      </div>

      <p v-if="!approvals.length" class="text-xs text-muted-foreground">
        No approval requests queued.
      </p>
      <div v-else class="space-y-2">
        <div
          v-for="req in approvals"
          :key="req.approval_id"
          class="flex flex-wrap items-center justify-between gap-3 rounded border border-border/70 bg-surface-muted/30 px-3 py-2 text-xs"
        >
          <div class="min-w-0 flex-1 space-y-0.5">
            <div class="flex flex-wrap items-center gap-2">
              <span class="font-medium text-foreground">{{ req.summary }}</span>
              <code class="rounded bg-surface px-1.5 py-0.5 font-mono text-[10px] text-subtle-foreground">
                {{ req.operation }}
              </code>
              <span
                class="rounded px-1.5 py-0.5 text-[10px] font-medium uppercase"
                :class="approvalBadgeClass(req.state)"
              >
                {{ req.state }}
              </span>
            </div>
            <p class="text-[11px] text-muted-foreground">
              Client: <span class="text-foreground">{{ req.principal_label }}</span>
              · Created {{ formatTime(req.created_at) }}
              <span v-if="req.state === 'pending'">
                · Expires {{ formatTime(req.expires_at) }}
              </span>
            </p>
            <p v-if="req.error_message" class="text-[11px] text-danger">
              {{ req.error_message }}
            </p>
          </div>
          <div v-if="req.state === 'pending'" class="flex items-center gap-2">
            <button
              type="button"
              class="rounded border border-success/60 bg-success/15 px-2.5 py-1 text-xs font-medium text-success transition hover:bg-success/25 disabled:opacity-50"
              :disabled="decidingApprovalId === req.approval_id"
              @click="handleApprove(req.approval_id)"
            >
              Approve
            </button>
            <button
              type="button"
              class="rounded border border-danger/50 px-2.5 py-1 text-xs text-danger transition hover:bg-danger/10 disabled:opacity-50"
              :disabled="decidingApprovalId === req.approval_id"
              @click="handleDeny(req.approval_id)"
            >
              Deny
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- One-time token reveal (never stored in Pinia/localStorage/Query cache) -->
    <div
      v-if="revealedToken"
      role="status"
      class="rounded-lg border border-accent/60 bg-accent/10 p-4 space-y-2"
    >
      <div class="flex items-center justify-between gap-2">
        <strong class="text-xs font-semibold text-foreground">
          New token created for {{ revealedLabel }} — copy it now
        </strong>
        <button
          type="button"
          class="rounded border border-border bg-surface px-2 py-0.5 text-[11px] text-muted-foreground hover:text-foreground"
          @click="dismissReveal"
        >
          Done
        </button>
      </div>
      <p class="text-xs text-muted-foreground">
        This secret is shown only once and cannot be retrieved later.
      </p>
      <div class="flex items-center gap-2">
        <code
          data-testid="revealed-external-token"
          class="flex-1 overflow-x-auto rounded border border-border bg-surface px-2.5 py-1.5 font-mono text-xs text-foreground"
          >{{ revealedToken }}</code
        >
        <button
          type="button"
          class="rounded border border-accent bg-accent px-2.5 py-1.5 text-xs font-medium text-accent-foreground"
          @click="copyValue('token', revealedToken)"
        >
          {{ copiedKey === "token" ? "Copied" : "Copy token" }}
        </button>
      </div>
    </div>

    <!-- Access Tokens -->
    <div class="rounded-lg border border-border bg-surface p-4 space-y-4">
      <div class="flex items-center justify-between gap-2">
        <div>
          <h3 class="text-sm font-semibold text-foreground">Access Tokens</h3>
          <p class="text-xs text-muted-foreground">
            Issue separate scoped tokens per harness so each can be audited and
            revoked independently.
          </p>
        </div>
        <button
          type="button"
          class="rounded border border-accent bg-accent px-2.5 py-1 text-xs font-medium text-accent-foreground transition hover:opacity-90"
          @click="showCreateForm = !showCreateForm"
        >
          {{ showCreateForm ? "Cancel" : "+ New token" }}
        </button>
      </div>

      <form
        v-if="showCreateForm"
        class="space-y-3 rounded border border-border/70 bg-surface-muted/30 p-3"
        @submit.prevent="createToken"
      >
        <div class="grid gap-3 sm:grid-cols-3">
          <label class="flex flex-col gap-1 text-xs text-subtle-foreground">
            <span>Label</span>
            <input
              v-model="newLabel"
              type="text"
              required
              maxlength="80"
              placeholder="e.g. Claude Code"
              class="rounded border border-border bg-input px-2.5 py-1.5 text-xs text-foreground"
            />
          </label>
          <label class="flex flex-col gap-1 text-xs text-subtle-foreground">
            <span>Permission preset</span>
            <select
              v-model="newPreset"
              class="rounded border border-border bg-input px-2.5 py-1.5 text-xs text-foreground"
            >
              <option value="observer">Observer (read-only)</option>
              <option value="agent_runner">
                Agent Runner (run &amp; observe agents)
              </option>
              <option value="project_automation">
                Project Automation (files, workflows, runs)
              </option>
              <option value="configuration_manager">
                Configuration Manager (settings, agents, prompts)
              </option>
              <option value="full_automation">
                Full Automation (all scopes; high-risk still approval-gated)
              </option>
              <option value="custom">Custom permissions</option>
            </select>
          </label>
          <label class="flex flex-col gap-1 text-xs text-subtle-foreground">
            <span>Expires in (days)</span>
            <input
              v-model.number="newTTLDays"
              type="number"
              min="1"
              max="365"
              class="rounded border border-border bg-input px-2.5 py-1.5 font-mono text-xs text-foreground"
            />
          </label>
        </div>

        <div class="grid gap-3 sm:grid-cols-3">
          <label class="flex flex-col gap-1 text-xs text-subtle-foreground">
            <span>Allowed agents (optional, comma-separated)</span>
            <input
              v-model="newAgentsAllowlist"
              type="text"
              placeholder="Leave blank for all"
              class="rounded border border-border bg-input px-2.5 py-1.5 font-mono text-xs text-foreground"
            />
          </label>
          <label class="flex flex-col gap-1 text-xs text-subtle-foreground">
            <span>Allowed project IDs (optional)</span>
            <input
              v-model="newProjectsAllowlist"
              type="text"
              placeholder="Leave blank for all"
              class="rounded border border-border bg-input px-2.5 py-1.5 font-mono text-xs text-foreground"
            />
          </label>
          <label class="flex flex-col gap-1 text-xs text-subtle-foreground">
            <span>Max concurrent runs</span>
            <input
              v-model.number="newMaxConcurrentRuns"
              type="number"
              min="1"
              max="16"
              class="rounded border border-border bg-input px-2.5 py-1.5 font-mono text-xs text-foreground"
            />
          </label>
        </div>

        <div v-if="newPreset === 'custom'" class="flex flex-wrap gap-3 pt-1">
          <label
            v-for="perm in supportedPermissions"
            :key="perm"
            class="inline-flex items-center gap-1.5 text-xs text-foreground"
          >
            <input
              v-model="newCustomPerms"
              type="checkbox"
              :value="perm"
              class="rounded border-border accent-accent"
            />
            <code class="font-mono text-[11px]">{{ perm }}</code>
          </label>
        </div>

        <div class="flex justify-end">
          <button
            type="submit"
            class="rounded border border-accent bg-accent px-3 py-1.5 text-xs font-medium text-accent-foreground disabled:opacity-50"
            :disabled="creating || !newLabel.trim()"
          >
            {{ creating ? "Creating…" : "Create token" }}
          </button>
        </div>
      </form>

      <p v-if="!tokens.length" class="text-xs text-muted-foreground">
        No external access tokens created yet.
      </p>
      <div v-else class="overflow-x-auto">
        <table class="w-full text-left text-xs">
          <thead>
            <tr class="border-b border-border text-[11px] uppercase tracking-wider text-subtle-foreground">
              <th class="py-2 pr-3">Name</th>
              <th class="py-2 pr-3">Preset</th>
              <th class="py-2 pr-3">Permissions</th>
              <th class="py-2 pr-3">Last used</th>
              <th class="py-2 pr-3">Status</th>
              <th class="py-2 text-right">Action</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="tok in tokens"
              :key="tok.id"
              class="border-b border-border/50 last:border-b-0"
            >
              <td class="py-2 pr-3 font-medium text-foreground">{{ tok.label }}</td>
              <td class="py-2 pr-3 text-muted-foreground">{{ tok.preset }}</td>
              <td class="py-2 pr-3 font-mono text-[11px] text-subtle-foreground">
                {{ tok.permissions.length > 5 ? `${tok.permissions.slice(0, 5).join(", ")} (+${tok.permissions.length - 5})` : tok.permissions.join(", ") }}
              </td>
              <td class="py-2 pr-3 text-muted-foreground">
                {{ tok.last_used_at ? formatTime(tok.last_used_at) : "Never" }}
              </td>
              <td class="py-2 pr-3">
                <span
                  class="rounded px-1.5 py-0.5 text-[11px] font-medium"
                  :class="
                    tok.revoked_at
                      ? 'bg-danger/15 text-danger'
                      : 'bg-success/15 text-success'
                  "
                >
                  {{ tok.revoked_at ? "Revoked" : "Active" }}
                </span>
              </td>
              <td class="py-2 text-right">
                <button
                  v-if="!tok.revoked_at"
                  type="button"
                  class="rounded border border-danger/50 px-2 py-0.5 text-[11px] text-danger transition hover:bg-danger/10"
                  @click="revokeToken(tok.id)"
                >
                  Revoke
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Approved Secret Destination Bindings -->
    <div
      v-if="secretBindings.length"
      class="rounded-lg border border-border bg-surface p-4 space-y-3"
    >
      <div>
        <h3 class="text-sm font-semibold text-foreground">
          Approved Secret Destination Bindings
        </h3>
        <p class="text-xs text-muted-foreground">
          Named secrets may only be sent to explicitly approved outbound origins.
        </p>
      </div>
      <div class="overflow-x-auto">
        <table class="w-full text-left text-xs">
          <thead>
            <tr class="border-b border-border text-[11px] uppercase tracking-wider text-subtle-foreground">
              <th class="py-1.5 pr-3">Secret</th>
              <th class="py-1.5 pr-3">Purpose</th>
              <th class="py-1.5 pr-3">Allowed Origin</th>
              <th class="py-1.5">Approved</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="b in secretBindings"
              :key="`${b.secret_name}:${b.purpose}:${b.allowed_origin}`"
              class="border-b border-border/40 last:border-b-0"
            >
              <td class="py-1.5 pr-3 font-mono text-foreground">{{ b.secret_name }}</td>
              <td class="py-1.5 pr-3 text-muted-foreground">{{ b.purpose }}</td>
              <td class="py-1.5 pr-3 font-mono text-subtle-foreground">{{ b.allowed_origin }}</td>
              <td class="py-1.5 text-muted-foreground">{{ formatTime(b.approved_at) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Audit Log -->
    <div class="rounded-lg border border-border bg-surface p-4 space-y-3">
      <div class="flex items-center justify-between gap-2">
        <div>
          <h3 class="text-sm font-semibold text-foreground">Audit Log</h3>
          <p class="text-xs text-muted-foreground">
            Recent external API, MCP, approval, and token administration events
            (secrets and payloads redacted).
          </p>
        </div>
        <button
          type="button"
          class="rounded border border-border bg-surface-muted px-2.5 py-1 text-xs text-foreground hover:bg-input"
          @click="refreshAudit"
        >
          Refresh
        </button>
      </div>

      <p v-if="!auditEvents.length" class="text-xs text-muted-foreground">
        No audit events recorded yet.
      </p>
      <div v-else class="max-h-64 overflow-auto">
        <table class="w-full text-left text-xs">
          <thead>
            <tr class="border-b border-border text-[11px] uppercase tracking-wider text-subtle-foreground">
              <th class="py-1.5 pr-3">Time</th>
              <th class="py-1.5 pr-3">Client</th>
              <th class="py-1.5 pr-3">Operation</th>
              <th class="py-1.5 pr-3">Transport</th>
              <th class="py-1.5 pr-3">Decision</th>
              <th class="py-1.5">Result</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="ev in auditEvents"
              :key="ev.event_id"
              class="border-b border-border/40 last:border-b-0"
            >
              <td class="py-1.5 pr-3 text-muted-foreground">
                {{ formatTime(ev.occurred_at) }}
              </td>
              <td class="py-1.5 pr-3 text-foreground">
                {{ ev.principal_label || ev.principal_id || "—" }}
              </td>
              <td class="py-1.5 pr-3 font-mono text-[11px] text-foreground">
                {{ ev.operation }}
              </td>
              <td class="py-1.5 pr-3 text-muted-foreground">{{ ev.transport }}</td>
              <td class="py-1.5 pr-3">
                <span
                  :class="
                    ev.decision === 'allow'
                      ? 'text-success'
                      : ev.decision === 'deny'
                        ? 'text-danger'
                        : 'text-warning'
                  "
                >
                  {{ ev.decision }}
                </span>
              </td>
              <td class="py-1.5 font-mono text-[11px] text-subtle-foreground">
                {{ ev.result_code }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import {
  approveExternalAccessRequest,
  createExternalAccessToken,
  denyExternalAccessRequest,
  getExternalAccessSettings,
  listExternalAccessApprovals,
  listExternalAccessAudit,
  listExternalAccessTokens,
  listExternalSecretBindings,
  revokeExternalAccessToken,
  updateExternalAccessSettings,
  type ExternalAccessApproval,
  type ExternalAccessAuditEvent,
  type ExternalAccessPreset,
  type ExternalAccessPrincipal,
  type ExternalAccessStatus,
  type ExternalSecretBinding,
} from "@/api/externalAccess";
import { writeClipboardText } from "@/lib/desktopClipboard";

const loading = ref(false);
const saving = ref(false);
const creating = ref(false);
const errorMessage = ref("");

const status = ref<ExternalAccessStatus | null>(null);
const supportedPermissions = ref<string[]>([]);
const enabledDraft = ref(false);
const portDraft = ref(41900);
const snippetMode = ref<"http" | "stdio">("http");

const tokens = ref<ExternalAccessPrincipal[]>([]);
const auditEvents = ref<ExternalAccessAuditEvent[]>([]);
const approvals = ref<ExternalAccessApproval[]>([]);
const secretBindings = ref<ExternalSecretBinding[]>([]);
const decidingApprovalId = ref("");

const showCreateForm = ref(false);
const newLabel = ref("");
const newPreset = ref<ExternalAccessPreset>("observer");
const newTTLDays = ref(90);
const newCustomPerms = ref<string[]>(["status:read"]);
const newAgentsAllowlist = ref("");
const newProjectsAllowlist = ref("");
const newMaxConcurrentRuns = ref(2);

const revealedToken = ref("");
const revealedLabel = ref("");
const copiedKey = ref("");
let copyTimer: ReturnType<typeof setTimeout> | undefined;

const pendingApprovalCount = computed(
  () => approvals.value.filter((a) => a.state === "pending").length,
);

const httpSnippet = computed(() =>
  JSON.stringify(
    {
      mcpServers: {
        manifold: {
          url: status.value?.mcp_endpoint || "http://127.0.0.1:41900/mcp",
          headers: {
            Authorization: "Bearer <YOUR_MANIFOLD_TOKEN>",
          },
        },
      },
    },
    null,
    2,
  ),
);

const stdioSnippet = computed(() =>
  JSON.stringify(
    {
      mcpServers: {
        manifold: {
          command: "/Applications/Manifold.app/Contents/MacOS/Manifold",
          args: ["mcp"],
          env: {
            MANIFOLD_API_URL:
              status.value?.mcp_endpoint || "http://127.0.0.1:41900/mcp",
            MANIFOLD_API_TOKEN: "<YOUR_MANIFOLD_TOKEN>",
          },
        },
      },
    },
    null,
    2,
  ),
);

const activeSnippet = computed(() =>
  snippetMode.value === "stdio" ? stdioSnippet.value : httpSnippet.value,
);

function parseCSV(raw: string): string[] | undefined {
  const parts = raw
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
  return parts.length ? parts : undefined;
}

function approvalBadgeClass(state: ExternalAccessApproval["state"]): string {
  switch (state) {
    case "pending":
      return "bg-warning/20 text-warning";
    case "committed":
      return "bg-success/15 text-success";
    case "denied":
    case "failed":
    case "revoked":
      return "bg-danger/15 text-danger";
    default:
      return "bg-surface-muted text-muted-foreground";
  }
}

async function loadAll() {
  loading.value = true;
  errorMessage.value = "";
  try {
    const [settingsRes, tokenList, auditList, approvalList, bindings] =
      await Promise.all([
        getExternalAccessSettings(),
        listExternalAccessTokens(),
        listExternalAccessAudit(50),
        listExternalAccessApprovals(),
        listExternalSecretBindings(),
      ]);
    status.value = settingsRes.status;
    supportedPermissions.value = settingsRes.supported_permissions ?? [];
    enabledDraft.value = settingsRes.status.enabled;
    portDraft.value = settingsRes.status.port || 41900;
    tokens.value = tokenList;
    auditEvents.value = auditList;
    approvals.value = approvalList;
    secretBindings.value = bindings;
  } catch (err: unknown) {
    errorMessage.value =
      err instanceof Error
        ? err.message
        : "Could not load external access settings.";
  } finally {
    loading.value = false;
  }
}

async function applySettings() {
  saving.value = true;
  errorMessage.value = "";
  try {
    const res = await updateExternalAccessSettings({
      enabled: enabledDraft.value,
      paused: enabledDraft.value ? false : Boolean(status.value?.paused),
      port: Number(portDraft.value) || 41900,
    });
    status.value = res.status;
    enabledDraft.value = res.status.enabled;
    portDraft.value = res.status.port || 41900;
    await refreshAudit();
  } catch (err: unknown) {
    const responseData = (
      err as {
        response?: { data?: { error?: string; status?: ExternalAccessStatus } };
      }
    )?.response?.data;
    if (responseData?.status) {
      status.value = responseData.status;
    }
    errorMessage.value =
      responseData?.error ||
      (err instanceof Error
        ? err.message
        : "Could not update external access settings.");
  } finally {
    saving.value = false;
  }
}

async function togglePause() {
  if (!status.value) return;
  saving.value = true;
  errorMessage.value = "";
  try {
    const res = await updateExternalAccessSettings({
      enabled: status.value.enabled,
      paused: !status.value.paused,
      port: status.value.port || 41900,
    });
    status.value = res.status;
    await refreshAudit();
  } catch (err: unknown) {
    errorMessage.value =
      err instanceof Error ? err.message : "Could not update pause state.";
  } finally {
    saving.value = false;
  }
}

async function createToken() {
  if (!newLabel.value.trim() || creating.value) return;
  creating.value = true;
  errorMessage.value = "";
  try {
    const agents = parseCSV(newAgentsAllowlist.value);
    const projects = parseCSV(newProjectsAllowlist.value);
    const res = await createExternalAccessToken({
      label: newLabel.value.trim(),
      preset: newPreset.value,
      permissions:
        newPreset.value === "custom" ? newCustomPerms.value : undefined,
      grants: {
        agents,
        projects,
        max_concurrent_runs: Number(newMaxConcurrentRuns.value) || 2,
      },
      ttl_days: Number(newTTLDays.value) || 90,
    });
    revealedToken.value = res.token;
    revealedLabel.value = res.principal.label;
    newLabel.value = "";
    newAgentsAllowlist.value = "";
    newProjectsAllowlist.value = "";
    showCreateForm.value = false;
    tokens.value = await listExternalAccessTokens();
    await refreshAudit();
  } catch (err: unknown) {
    errorMessage.value =
      err instanceof Error ? err.message : "Could not create external token.";
  } finally {
    creating.value = false;
  }
}

async function revokeToken(id: string) {
  errorMessage.value = "";
  try {
    await revokeExternalAccessToken(id);
    tokens.value = await listExternalAccessTokens();
    await Promise.all([refreshApprovals(), refreshAudit()]);
  } catch (err: unknown) {
    errorMessage.value =
      err instanceof Error ? err.message : "Could not revoke token.";
  }
}

async function handleApprove(approvalId: string) {
  decidingApprovalId.value = approvalId;
  errorMessage.value = "";
  try {
    await approveExternalAccessRequest(approvalId);
    await Promise.all([refreshApprovals(), refreshAudit()]);
    secretBindings.value = await listExternalSecretBindings();
  } catch (err: unknown) {
    const responseData = (
      err as { response?: { data?: { error?: string } } }
    )?.response?.data;
    errorMessage.value =
      responseData?.error ||
      (err instanceof Error ? err.message : "Could not approve request.");
    await refreshApprovals();
  } finally {
    decidingApprovalId.value = "";
  }
}

async function handleDeny(approvalId: string) {
  decidingApprovalId.value = approvalId;
  errorMessage.value = "";
  try {
    await denyExternalAccessRequest(approvalId);
    await Promise.all([refreshApprovals(), refreshAudit()]);
  } catch (err: unknown) {
    errorMessage.value =
      err instanceof Error ? err.message : "Could not deny request.";
  } finally {
    decidingApprovalId.value = "";
  }
}

async function refreshApprovals() {
  try {
    approvals.value = await listExternalAccessApprovals();
  } catch {
    // Ignore transient refresh failure; primary banner handles load errors.
  }
}

async function refreshAudit() {
  try {
    auditEvents.value = await listExternalAccessAudit(50);
  } catch {
    // Ignore transient refresh failure; primary banner handles load errors.
  }
}

function dismissReveal() {
  revealedToken.value = "";
  revealedLabel.value = "";
}

async function copyValue(key: string, value: string) {
  if (!value) return;
  const ok = await writeClipboardText(value);
  if (!ok) return;
  copiedKey.value = key;
  if (copyTimer) clearTimeout(copyTimer);
  copyTimer = setTimeout(() => {
    copiedKey.value = "";
  }, 1500);
}

function formatTime(iso: string): string {
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return iso;
  return dt.toLocaleString();
}

onMounted(() => {
  void loadAll();
});

onBeforeUnmount(() => {
  dismissReveal();
  if (copyTimer) clearTimeout(copyTimer);
});
</script>
