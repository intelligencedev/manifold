<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from "vue";
import {
  fetchProviderOAuthAccounts,
  signOutProviderOAuth,
  type ProviderAccountStatus,
} from "@/api/client";
import { useProviderSignIn } from "@/composables/useProviderSignIn";

const providers = [
  { id: "openai-account", label: "ChatGPT" },
  { id: "anthropic-account", label: "Claude" },
] as const;
type Provider = (typeof providers)[number]["id"];
const accounts = ref<ProviderAccountStatus[]>([]);
const loading = ref(false);
const loaded = ref(false);
const signingOut = ref(false);
const message = ref("");
let disposed = false;
onScopeDispose(() => {
  disposed = true;
});
const { start, cancel, pending, error } = useProviderSignIn(
  () => void refresh(),
);
const busy = computed(() => pending.value || loading.value || signingOut.value);
const rows = computed(() =>
  providers.map(({ id, label }) => {
    const account = accounts.value.find((item) => item.provider === id);
    return {
      id,
      label,
      signedIn: account?.signed_in,
      identity: account?.email || account?.org_name || "Connected",
    };
  }),
);

async function refresh() {
  if (disposed || busy.value) return;
  loading.value = true;
  message.value = "";
  error.value = "";
  try {
    const result = await fetchProviderOAuthAccounts();
    if (disposed) return;
    if (
      !Array.isArray(result) ||
      result.some(
        (item) =>
          typeof item?.provider !== "string" ||
          typeof item.signed_in !== "boolean",
      )
    )
      throw new Error("Invalid account status");
    accounts.value = result;
    loaded.value = true;
  } catch {
    if (!disposed) message.value = "Unable to load accounts. Refresh to retry.";
  } finally {
    loading.value = false;
  }
}
async function signOut(provider: Provider) {
  if (busy.value) return;
  signingOut.value = true;
  message.value = "";
  error.value = "";
  try {
    await signOutProviderOAuth(provider);
    if (disposed) return;
    accounts.value = accounts.value.filter(
      (item) => item.provider !== provider,
    );
    message.value = "Signed out.";
  } catch {
    if (!disposed) message.value = "Unable to sign out. Try again.";
  } finally {
    signingOut.value = false;
  }
}
function connect(provider: Provider) {
  if (busy.value) return;
  message.value = "";
  void start(provider);
}
onMounted(refresh);
</script>
<template>
  <section
    class="rounded border border-border/70 bg-surface-muted/40 p-3"
    aria-label="Subscription accounts"
  >
    <div class="flex items-center justify-between gap-3">
      <div>
        <h3 class="text-sm font-medium text-foreground">
          Subscription accounts
        </h3>
        <p class="text-xs text-subtle-foreground">
          Connect a ChatGPT or Claude subscription without storing an API key.
        </p>
      </div>
      <button
        type="button"
        class="rounded border border-border px-2.5 py-1.5 text-xs"
        :disabled="busy"
        @click="refresh"
      >
        Refresh
      </button>
    </div>
    <div v-if="loaded" class="mt-3 space-y-2">
      <div
        v-for="account in rows"
        :key="account.id"
        class="flex flex-wrap items-center justify-between gap-3 text-sm"
      >
        <div>
          <span class="font-medium text-foreground">{{ account.label }}</span>
          <span class="ml-2 break-all text-xs text-subtle-foreground">{{
            account.signedIn ? account.identity : "Not connected"
          }}</span>
        </div>
        <div class="flex gap-2">
          <button
            type="button"
            :disabled="busy"
            class="rounded border border-accent px-2 py-1 text-xs font-medium text-accent"
            @click="connect(account.id)"
          >
            {{ account.signedIn ? "Reconnect" : "Connect" }}
          </button>
          <button
            v-if="account.signedIn"
            type="button"
            :disabled="busy"
            class="rounded border border-danger/60 px-2 py-1 text-xs font-medium text-danger"
            @click="signOut(account.id)"
          >
            Sign out
          </button>
        </div>
      </div>
    </div>
    <p role="status" class="mt-2 text-xs text-subtle-foreground">
      <template v-if="pending"
        >Finish sign-in in your browser.
        <button class="underline" type="button" @click="cancel">
          Cancel
        </button></template
      >
      <template v-else>{{
        loading ? "Loading accounts…" : error || message
      }}</template>
    </p>
  </section>
</template>
