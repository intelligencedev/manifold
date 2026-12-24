<template>
  <template v-if="access?.supported">
    <div class="space-y-1 text-sm">
      <strong>Click and type in other apps</strong>
      <p class="text-xs text-muted-foreground">
        macOS calls this {{ access.controlPage }}
      </p>
      <span v-if="access.accessibility" class="text-xs text-muted-foreground">{{
        access.perApp ? "Allowed for the apps you chose" : "Allowed"
      }}</span>
      <AppButton v-else size="sm" @click="allow('accessibility')">{{
        next("accessibility")
      }}</AppButton>
    </div>
    <div class="space-y-1 text-sm">
      <strong>See other apps</strong>
      <p class="text-xs text-muted-foreground">
        macOS calls this {{ access.screenPage }}
      </p>
      <span v-if="access.screen" class="text-xs text-muted-foreground"
        >Allowed</span
      >
      <span
        v-else-if="!access.accessibility"
        class="text-xs text-muted-foreground"
        >Allow the one above first</span
      >
      <AppButton v-else size="sm" @click="allow('screen')">{{
        next("screen")
      }}</AppButton>
    </div>
    <div class="space-y-1 text-sm">
      <strong>Test picture</strong>
      <p class="text-xs text-muted-foreground">
        Manifold looks at the screen once and keeps nothing. macOS may ask you
        about it now, and then not during a task
      </p>
      <span v-if="!allowed" class="text-xs text-muted-foreground"
        >Allow both above first</span
      >
      <span v-else-if="!access.ready" class="text-xs text-muted-foreground"
        >Restart Manifold first</span
      >
      <span v-else class="inline-flex flex-wrap items-center gap-3">
        <span
          v-if="testing || access.picture"
          class="text-xs text-muted-foreground"
          >{{ testing ? "If macOS asks, answer it" : "Received" }}</span
        >
        <AppButton size="sm" :disabled="testing" @click="test">{{
          testing
            ? "Looking…"
            : access.picture
              ? "Test again"
              : "Take a test picture"
        }}</AppButton>
      </span>
    </div>
    <div
      v-if="help || (allowed && !access.ready)"
      class="text-sm text-muted-foreground"
    >
      <p v-if="help">{{ help }}</p>
      <p v-else>macOS allows it. Restart Manifold to start using it.</p>
      <RestartNowButton v-if="access.accessibility" class="mt-2" />
    </div>
    <p v-if="error" class="text-sm text-danger" role="alert">{{ error }}</p>
  </template>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import { useQuery } from "@tanstack/vue-query";
import AppButton from "@/components/ui/AppButton.vue";

import { ComputerUse, isDesktop } from "@/lib/native";
import RestartNowButton from "./RestartNowButton.vue";

/**
 * What macOS has to allow before an agent can use the screen, one at a time:
 * it drops a second question while the first is open.
 */
type Kind = "accessibility" | "screen";

// macOS does not say when a switch changes, so this looks while it is shown.
const { data: access, refetch } = useQuery({
  queryKey: ["screen-access"],
  queryFn: () => ComputerUse.Access(),
  enabled: isDesktop,
  refetchInterval: 2_000,
  retry: false,
});
const allowed = computed(
  () => Boolean(access.value?.accessibility) && Boolean(access.value?.screen),
);

const asked = (kind: Kind) => access.value?.asked?.includes(kind) ?? false;
/** macOS asks only once. After that the person changes it in its settings. */
const next = (kind: Kind) =>
  asked(kind) ? "Open System Settings" : "Ask macOS";

const help = computed(() => {
  const now = access.value;
  if (!now) return "";
  if (!now.accessibility && asked("accessibility")) {
    return now.perApp
      ? `In System Settings, under ${now.controlPage}, press + and choose ${now.app}. Then choose the apps that agents may use.`
      : `In System Settings, under ${now.controlPage}, turn on ${now.app}.`;
  }
  if (now.accessibility && !now.screen && asked("screen")) {
    return `In System Settings, under ${now.screenPage}, turn on ${now.app}. If it is on already, restart Manifold.`;
  }
  return "";
});

const error = ref("");
async function allow(kind: Kind) {
  error.value = "";
  try {
    if (asked(kind)) await ComputerUse.OpenAccess(kind);
    else await ComputerUse.RequestAccess();
  } catch {
    error.value =
      "That did not work. Open System Settings yourself and look under Privacy & Security.";
  }
  void refetch();
}

const testing = ref(false);
async function test() {
  error.value = "";
  testing.value = true;
  try {
    await ComputerUse.TestPicture();
  } catch {
    error.value =
      "The test did not finish. If macOS asked about the screen, choose Allow and test again. If a task is running, wait until it ends.";
  } finally {
    testing.value = false;
    void refetch();
  }
}
</script>
