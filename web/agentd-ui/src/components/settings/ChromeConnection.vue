<template>
  <p v-if="disabled" class="text-sm text-subtle-foreground">
    Chrome pairing is unavailable. Check the local desktop SQLite connection and
    the browser.enabled and browser.chrome.enabled settings.
  </p>
  <section
    v-if="available || error"
    class="max-w-xl space-y-3"
    aria-labelledby="chrome-heading"
  >
    <h2 id="chrome-heading" class="font-semibold">Connected Chrome</h2>
    <ChromeInstaller
      v-if="installer && available"
      :connected="!!session?.connected"
      :version="session?.extensionVersion"
    />
    <p v-if="session?.connected" role="status">
      Connected to
      <bdi>{{
        session.origin === "https://*"
          ? "All HTTPS websites (read only)"
          : session.origin
      }}</bdi>
      until disconnected. Choose Chrome → Allow in each chat. Use Stop to end
      access for one chat.
    </p>
    <template v-else-if="available">
      <p>
        Connect a Chrome profile. Each approved chat has its own background tab
        group. The selected specialist, orchestrator and its delegated
        specialists can read signed-in pages and send their text to the model.
      </p>
      <p class="text-sm text-subtle-foreground">
        In Manifold for Chrome, choose <strong>All HTTPS websites</strong> for
        read-only research or <strong>This site only</strong> for one site.
        Approve the Chrome permission, reopen the popup if needed, then create a
        key here and paste it into the extension.
      </p>
      <p
        v-if="session?.issue && issues[session.issue]"
        role="status"
        class="text-sm text-amber-500"
      >
        {{ issues[session.issue] }}
      </p>
      <div v-if="invitation" class="rounded border border-border p-3">
        <p class="mb-2 text-sm">
          Expires in {{ seconds }} seconds. Never paste this key into chat or a
          website.
        </p>
        <input
          ref="keyField"
          aria-label="One-time Chrome key"
          class="w-full select-all rounded bg-surface p-2 font-mono text-sm"
          readonly
          :value="invitation"
          @focus="selectKey"
        />
        <AppButton size="sm" class="mt-2" @click="copyKey">Copy key</AppButton>
        <span role="status" class="ml-2 text-sm">{{ copyNotice }}</span>
      </div>
      <p v-else-if="session?.pending">
        Waiting for Chrome. Cancel to create a new key.
      </p>
    </template>
    <p v-if="error" role="alert">
      Could not confirm the connection. Refresh and try again.
    </p>
    <div class="flex gap-2">
      <AppButton
        size="sm"
        :disabled="busy"
        v-if="session?.connected || session?.pending"
        @click="request('DELETE')"
        >{{
          session.connected ? "Disconnect Chrome" : "Cancel pairing"
        }}</AppButton
      >
      <AppButton
        size="sm"
        :disabled="busy"
        v-else-if="available"
        @click="request('POST')"
        >Create pairing key</AppButton
      >
      <AppButton
        size="sm"
        variant="ghost"
        :disabled="busy"
        @click="request('GET')"
        >Refresh</AppButton
      >
    </div>
  </section>
</template>
<script setup lang="ts">
import { ref, onMounted, onUnmounted } from "vue";
import { apiClient } from "@/api/clientCore";
import AppButton from "@/components/ui/AppButton.vue";
import ChromeInstaller from "./ChromeInstaller.vue";
defineProps<{ installer?: boolean }>();
type State = {
  extensionVersion?: string;
  connected?: boolean;
  pending?: boolean;
  origin?: string;
  invitation?: string;
  issue?: string;
};
const emit = defineEmits<{ connected: [] }>();
const issues: Record<string, string> = {
  expired:
    "Pairing timed out. Check Chrome’s site permission before creating another key.",
  key: "Key verification failed. Cancel pairing and create another key.",
  storage:
    "Could not initialize browser storage. Check the desktop SQLite database.",
  site: "This website is outside the allowed Chrome origins.",
  disconnected: "Chrome disconnected. Pair again to resume.",
};
const keyField = ref<HTMLInputElement>();
const copyNotice = ref("");
async function copyKey() {
  const value = invitation.value;
  if (!value) return;
  try {
    await navigator.clipboard.writeText(value);
    if (value === invitation.value) copyNotice.value = "Copied";
  } catch {
    if (value === invitation.value) {
      keyField.value?.focus();
      keyField.value?.select();
      copyNotice.value = "Key selected. Use the copy shortcut.";
    }
  }
}
const seconds = ref(0);
const disabled = ref(false);
const session = ref<State>(),
  invitation = ref(""),
  busy = ref(false),
  error = ref(false),
  available = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined,
  expiry: ReturnType<typeof setInterval> | undefined,
  disposed = false;
function selectKey(e: FocusEvent) {
  (e.target as HTMLInputElement).select();
}
async function request(method: "GET" | "POST" | "DELETE") {
  if (busy.value || disposed) return;
  busy.value = true;
  clearTimeout(timer);
  try {
    const response = await apiClient.request<State>({
      method,
      url: "/browser/chrome/connection",
      headers: { "X-Manifold-Browser": "1" },
    });
    if (disposed) return;
    available.value = response.status !== 204;
    disabled.value = !available.value;
    if (!available.value) {
      invitation.value = "";
      session.value = undefined;
      return;
    }
    if (method === "POST" && response.data.invitation) {
      session.value = { pending: true };
      copyNotice.value = "";
      invitation.value = response.data.invitation;
      clearInterval(expiry);
      const end = Date.now() + 60000;
      seconds.value = 60;
      expiry = setInterval(() => {
        seconds.value = Math.max(0, Math.ceil((end - Date.now()) / 1000));
        if (!seconds.value) {
          invitation.value = "";
          clearInterval(expiry);
          void request("GET");
        }
      }, 1000);
    } else {
      session.value = response.data;
      if (!session.value.pending) {
        invitation.value = "";
        clearInterval(expiry);
      }
      if (session.value.connected) emit("connected");
    }
    error.value = false;
  } catch {
    error.value = true;
  } finally {
    busy.value = false;
    if (
      !disposed &&
      available.value &&
      (session.value?.pending || session.value?.connected)
    )
      timer = setTimeout(
        () => request("GET"),
        session.value?.pending ? 1500 : 10000,
      );
  }
}
onMounted(() => request("GET"));
onUnmounted(() => {
  disposed = true;
  clearTimeout(timer);
  clearInterval(expiry);
  invitation.value = "";
});
</script>
