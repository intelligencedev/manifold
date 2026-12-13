<template>
  <div
    v-if="native?.InstallChromeExtension"
    class="space-y-2 rounded border border-border p-3 text-sm"
  >
    <div class="flex flex-wrap items-center gap-3">
      <AppButton size="sm" :disabled="busy" @click="install"
        >Install Chrome Extension</AppButton
      >
      <span v-if="bundled" class="text-subtle-foreground"
        >Bundled {{ bundled }}</span
      >
    </div>
    <p
      v-if="connected && bundled"
      role="status"
      :class="version !== bundled ? 'text-amber-500' : 'text-subtle-foreground'"
    >
      {{
        version
          ? "Connected version " + version + "."
          : "The connected extension did not report its version."
      }}
      <template v-if="version !== bundled"
        >Use the bundled version for this build. Disconnect Chrome before
        switching folders, then pair again.</template
      >
    </p>
    <p v-if="failure" role="alert">
      Could not prepare the folder. Check write access and move any modified
      copy of this version aside before retrying.
    </p>
    <template v-if="folder">
      <p role="status">
        Folder ready. Keep it here so Chrome can load it after a restart.
      </p>
      <code class="block select-all break-all">{{ folder }}</code>
      <ol class="list-decimal space-y-1 pl-5">
        <li>
          In your intended Chrome profile, open
          <code class="select-all">chrome://extensions</code> and enable
          Developer mode.
        </li>
        <li>
          Choose <strong>Load unpacked</strong> and select the folder above. On
          Mac, press ⌘⇧G in the chooser and paste the path.
        </li>
        <li>
          Check that Manifold for Chrome shows {{ bundled }}. If Chrome keeps
          the old folder, remove the old unpacked extension and load this folder
          again.
        </li>
        <li>
          Open the extension on an HTTPS page, choose access, then create a
          pairing key here.
        </li>
      </ol>
    </template>
    <p v-else class="text-subtle-foreground">
      Prepares a local folder for Chrome’s Load unpacked option. You approve
      installation in Chrome.
    </p>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import AppButton from "@/components/ui/AppButton.vue";
defineProps<{ connected: boolean; version?: string }>();
type Installer = {
  ChromeExtensionVersion(): Promise<string>;
  InstallChromeExtension(): Promise<string>;
};
const native = (
  window as unknown as { go?: { desktop?: { Browser?: Installer } } }
).go?.desktop?.Browser;
const folder = ref(""),
  bundled = ref(""),
  busy = ref(false),
  failure = ref(false);
onMounted(async () => {
  if (!native?.ChromeExtensionVersion) return;
  try {
    bundled.value = await native.ChromeExtensionVersion();
  } catch {
    failure.value = true;
  }
});
async function install() {
  if (!native || busy.value) return;
  busy.value = true;
  failure.value = false;
  folder.value = "";
  try {
    folder.value = await native.InstallChromeExtension();
  } catch {
    failure.value = true;
  } finally {
    busy.value = false;
  }
}
</script>
