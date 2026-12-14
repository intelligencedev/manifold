<template>
  <section
    class="max-w-xl space-y-4"
    aria-labelledby="browser-settings-heading"
  >
    <h2 id="browser-settings-heading" class="font-semibold">
      Isolated Chromium
    </h2>
    <p v-if="error" role="alert">
      Could not confirm the saved preferences. Reload before trying again.
    </p>
    <p v-else-if="busy" role="status">Checking browser settings…</p>
    <p v-else-if="unavailable" role="status">
      Isolated Chromium could not start. Chat is still available. Restore the
      approved runtime and restart Manifold to retry. Site permissions stay
      unchanged.
    </p>
    <p v-else-if="!settings">
      Disabled on this host. Managed browsing requires an approved headless
      shell and a list of allowed websites in the host configuration.
    </p>
    <fieldset v-if="settings" :disabled="busy" class="space-y-3">
      <legend class="text-sm">
        Each run requires site approval in chat. Changing these settings stops
        your active browser sessions.
      </legend>
      <ul class="my-2 text-sm text-subtle-foreground">
        <li v-for="site in settings.sites" :key="site">{{ site }}</li>
      </ul>
      <label class="flex gap-2"
        ><input v-model="settings.preferences.paused" type="checkbox" /> Pause
        managed browsing</label
      >
      <label class="flex gap-2"
        ><input v-model="settings.preferences.textOnly" type="checkbox" /> Block
        screenshot capture</label
      >
      <label v-if="settings.drafts" class="flex gap-2"
        ><input v-model="settings.preferences.noEdits" type="checkbox" /> Block
        draft edits</label
      >
      <p v-else>Draft edits are disabled on this host.</p>
      <AppButton
        size="sm"
        variant="accent"
        :disabled="busy || error"
        @click="refresh(true)"
        >Save and stop sessions</AppButton
      >
    </fieldset>
    <AppButton v-if="error" size="sm" @click="refresh(false)">Reload</AppButton>
    <p v-if="saved" role="status">
      Preferences saved. Active browser sessions stopped.
    </p>
    <h3 class="font-semibold">Safari profile</h3>
    <p class="text-sm">
      Check the profile paired in ManifoldProbe. This check does not open Safari
      or grant agents access to tabs or websites.
    </p>
    <AppButton size="sm" :disabled="checking" @click="checkSafari">{{
      checking ? "Checking Safari…" : "Test Safari connection"
    }}</AppButton>
    <p v-if="message" role="status">Last check · {{ message }}</p>
  </section>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import {
  checkSafariHealth,
  browserSettings,
  type BrowserSettings,
} from "@/api/browser";
import AppButton from "@/components/ui/AppButton.vue";
const checking = ref(false),
  message = ref("");
const messages = new Map([
  ["native", "Verified by native push."],
  ["pull", "Verified by profile pull."],
  ["off", "Safari checks are disabled in the host configuration."],
  ["unsupported", "Safari checks require macOS."],
  [
    "missing",
    "Install the signed ManifoldProbe app in your user Applications folder.",
  ],
  ["unconfigured", "The host has no trusted ManifoldProbe build configured."],
  [
    "untrusted",
    "The signed app could not be verified. Check the configured build fingerprint.",
  ],
  ["busy", "Another check is running. Try again shortly."],
  ["closed", "Open Safari in the paired profile and try again."],
  ["disabled", "Enable ManifoldProbe in the paired Safari profile."],
  ["unpaired", "Pair a profile in ManifoldProbe first."],
  ["timeout", "No verified reply. Open the paired Safari popup and try again."],
]);
async function checkSafari() {
  if (checking.value) return;
  checking.value = true;
  message.value = "";
  try {
    message.value =
      messages.get(await checkSafariHealth()) ??
      "Could not verify the paired profile.";
  } catch {
    message.value =
      "Check failed. Use the local single-user Manifold desktop app.";
  } finally {
    checking.value = false;
  }
}
const settings = ref<BrowserSettings>();
const unavailable = ref(false);
const busy = ref(true),
  saved = ref(false),
  error = ref(false);
async function refresh(save: boolean) {
  busy.value = true;
  error.value = false;
  saved.value = false;
  try {
    const result = await browserSettings(
      save ? settings.value?.preferences : undefined,
    );
    unavailable.value = !!result && "unavailable" in result;
    settings.value = result && "preferences" in result ? result : undefined;
    saved.value = save && !!settings.value;
  } catch {
    error.value = true;
  } finally {
    busy.value = false;
  }
}
onMounted(() => refresh(false));
</script>
