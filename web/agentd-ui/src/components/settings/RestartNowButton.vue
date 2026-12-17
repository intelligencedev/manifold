<template>
  <span v-if="available" class="inline-flex flex-wrap items-center gap-2">
    <button
      type="button"
      data-testid="restart-now"
      class="rounded-md border border-border px-3 py-1.5 text-xs font-medium text-foreground disabled:opacity-50"
      :disabled="restarting"
      @click="restart"
    >
      {{ restarting ? "Restarting…" : "Restart now" }}
    </button>
    <span v-if="error" role="alert" class="text-xs text-danger">{{
      error
    }}</span>
  </span>
</template>

<script setup lang="ts">
import { onMounted, ref } from "vue";
import { confirmDialog } from "@/composables/dialogs";
import { isDesktop, Relaunch } from "@/lib/native";

// Shown next to a "Restart required" notice. Hidden in a browser and where the
// host cannot reopen itself, so the notice's own "quit and reopen" text stays
// the instruction there.
const available = ref(false);
const restarting = ref(false);
const error = ref("");

onMounted(async () => {
  if (!isDesktop()) return;
  try {
    available.value = (await Relaunch.Available()) === true;
  } catch {
    available.value = false;
  }
});

async function restart() {
  if (restarting.value) return;
  error.value = "";
  const confirmed = await confirmDialog(
    "Manifold will quit and reopen to apply the saved settings. Unsent text in open chats may be lost; running chats continue after reopening.",
    { title: "Restart Manifold?", confirmLabel: "Restart" },
  );
  if (!confirmed) return;
  restarting.value = true;
  try {
    await Relaunch.Restart();
  } catch {
    restarting.value = false;
    error.value = "Could not restart. Quit and reopen Manifold instead.";
  }
}
</script>
