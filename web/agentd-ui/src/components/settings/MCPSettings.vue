<script setup lang="ts">
import { onMounted, onScopeDispose, ref } from "vue";
import { startMCPOAuth } from "@/api/mcp";
import { connectDesktopMCPOAuth } from "@/lib/desktopMCPOAuth";
import { openDesktopExternalURL } from "@/lib/desktopExternalLinks";
import { isDesktop } from "@/lib/native";
import type { MCPServer } from "@/types/mcp";
import MCPServersPanel from "./MCPServersPanel.vue";

const panel = ref<{ refresh: () => Promise<void> }>();
const status = ref("");
const pending = ref(false);
let serverID: number | undefined;
let popup: Window | null = null;
let generation = 0;
let disconnect: (() => void) | undefined;

function stop() {
  generation++;
  pending.value = false;
  status.value = "";
  serverID = undefined;
  popup = null;
}
function complete(id?: number) {
  if (!pending.value || (serverID ?? 0) !== (id ?? 0)) return;
  stop();
  status.value = "MCP authorization complete.";
  void panel.value?.refresh();
}
function message(event: MessageEvent) {
  if (
    !popup ||
    event.source !== popup ||
    event.origin !== window.location.origin ||
    event.data?.type !== "mcp-oauth-success"
  )
    return;
  complete(serverID);
}

async function connect(server: MCPServer) {
  if (!server.url || pending.value) return;
  const current = ++generation;
  pending.value = true;
  serverID = server.id;
  status.value = "Opening authorization…";
  try {
    const result = await startMCPOAuth(server.id, server.url);
    if (current !== generation) return;
    const url = new URL(result.redirectUrl);
    if (
      url.username ||
      url.password ||
      !(
        url.protocol === "https:" ||
        (url.protocol === "http:" &&
          ["127.0.0.1", "[::1]", "localhost"].includes(url.hostname))
      )
    )
      throw new Error();
    if (isDesktop()) {
      if (!(await openDesktopExternalURL(url.href))) throw new Error();
    } else {
      popup = window.open(url.href, "mcp_oauth", "width=600,height=700");
      if (!popup) throw new Error();
    }
    if (current === generation)
      status.value =
        "Complete authorization in your browser. This list will refresh automatically.";
  } catch {
    if (current !== generation) return;
    stop();
    status.value =
      "Unable to open authorization. Check the server settings and retry.";
  }
}
onMounted(() => {
  if (isDesktop()) disconnect = connectDesktopMCPOAuth(complete);
  else window.addEventListener("message", message);
});
onScopeDispose(() => {
  stop();
  disconnect?.();
  window.removeEventListener("message", message);
});
</script>
<template>
  <div
    v-if="status"
    role="status"
    class="rounded border border-border/70 bg-surface-muted/50 px-3 py-2 text-sm text-subtle-foreground"
  >
    {{ status }}
    <button type="button" v-if="pending" class="underline" @click="stop">
      Stop waiting
    </button>
  </div>
  <MCPServersPanel ref="panel" @connect="connect" />
</template>
