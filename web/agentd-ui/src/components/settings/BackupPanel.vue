<script setup lang="ts">
import { onMounted, ref } from "vue";
import { Backups } from "@/lib/native";
import AppButton from "@/components/ui/AppButton.vue";

type Action = Exclude<keyof typeof Backups, "Status">;
const status = ref<Awaited<ReturnType<typeof Backups.Status>>>();
const busy = ref<Action>();
const error = ref("");
const message = ref("");
const failures: Record<Action, string> = {
  Backup:
    "Backup failed. Finish outstanding tasks, check free space and choose a new .manifold file.",
  Restore:
    "Could not restore. Check the backup, free space and original profile key. Your current database is unchanged.",
  ChooseWorkspace:
    "Choose a working folder outside the private Manifold profile.",
  Rollback:
    "The previous database is unavailable. Check storage or preview a backup.",
};

async function refresh() {
  try {
    status.value = await Backups.Status();
  } catch {
    error.value =
      "Storage information is unavailable. You can still check the database or preview a backup.";
  }
}

async function run(action: Action) {
  if (busy.value) return;
  busy.value = action;
  message.value = error.value = "";
  try {
    if (!(await Backups[action]())) return;
    message.value =
      action === "Backup" ? "Backup saved." : "Storage selection saved.";
    await refresh();
  } catch {
    error.value = failures[action];
  } finally {
    busy.value = undefined;
  }
}

onMounted(refresh);
</script>

<template>
  <section
    class="max-w-xl space-y-4 border-b border-border/70 pb-6 text-sm text-foreground"
    aria-labelledby="backup-title"
  >
    <h3 id="backup-title" class="font-semibold">Workspace and backups</h3>
    <dl
      v-if="status"
      class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 rounded-md border border-border/70 bg-surface-muted/50 p-4"
    >
      <dt class="text-subtle-foreground">Working folder</dt>
      <dd class="break-all">{{ status.workdir }}</dd>
      <template
        v-if="status.nextWorkdir && status.nextWorkdir !== status.workdir"
      >
        <dt class="text-subtle-foreground">Next launch</dt>
        <dd class="break-all">{{ status.nextWorkdir }}</dd>
      </template>
      <dt class="text-subtle-foreground">Database</dt>
      <dd class="break-all">{{ status.database }}</dd>
      <dt class="text-subtle-foreground">Profile drive</dt>
      <dd>
        {{
          status.freeBytes > 0 || status.lowSpace
            ? (status.freeBytes / 2 ** 30).toFixed(2) + " GiB available"
            : "Free space unknown"
        }}
      </dd>
    </dl>
    <AppButton size="sm" :disabled="!!busy" @click="run('ChooseWorkspace')"
      >Choose Working Folder…</AppButton
    >
    <p>
      Encrypted backups include the database and its stored artifacts. They
      require this profile’s original key. Back up project files separately.
      Provider settings stay on this device.
    </p>
    <p v-if="status?.lowSpace" class="text-danger-foreground">
      Free up space on the profile drive before making a backup.
    </p>
    <div class="flex flex-wrap gap-2">
      <AppButton
        size="sm"
        variant="accent"
        :disabled="!!busy || !status || status.lowSpace"
        @click="run('Backup')"
        >Back Up Database…</AppButton
      >
      <AppButton size="sm" :disabled="!!busy" @click="run('Restore')"
        >Preview Restore…</AppButton
      >
      <AppButton
        v-if="status?.canRollback"
        size="sm"
        :disabled="!!busy"
        @click="run('Rollback')"
        >Use Previous Database…</AppButton
      >
    </div>
    <div aria-live="polite">
      <p v-if="busy">
        {{
          busy === "Backup"
            ? "Preparing backup…"
            : busy === "Restore"
              ? "Checking backup…"
              : "Waiting for selection…"
        }}
      </p>
      <p v-else-if="message">{{ message }}</p>
      <p v-if="status?.pending">
        Quit and reopen Manifold to apply the saved selection. Your current
        session still uses the locations shown above.
      </p>
    </div>
    <p v-if="error" role="alert" class="text-danger-foreground">{{ error }}</p>
  </section>
</template>
