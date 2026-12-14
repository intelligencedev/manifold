<script setup lang="ts">
import { onMounted, ref } from "vue";
import AppButton from "@/components/ui/AppButton.vue";
import { Diagnostics, type HistoryStatus } from "@/lib/native";

const history = ref<HistoryStatus>();
const days = ref(30);
const paused = ref(false);
const period = ref("24h");
const preview = ref("");
const busy = ref(false);
const confirm = ref<"clear" | "update">();
const error = ref("");
const notice = ref("");
type Action =
  | "reveal"
  | "status"
  | "retry"
  | "update"
  | "clear"
  | "preview"
  | "save";

async function run(action: Action) {
  if (busy.value) return;
  if (
    action === "clear" ||
    (action === "update" && days.value < (history.value?.days ?? 0))
  ) {
    if (confirm.value !== action) {
      confirm.value = action;
      return;
    }
  }
  busy.value = true;
  confirm.value = undefined;
  error.value = notice.value = "";
  try {
    if (action === "reveal") {
      await Diagnostics.RevealLog();
      return;
    }
    if (action === "save") {
      if (await Diagnostics.Save(preview.value)) {
        preview.value = "";
        notice.value = "Report saved.";
      }
      return;
    }
    preview.value = "";
    if (action === "preview") {
      preview.value = await Diagnostics.Preview(period.value);
      return;
    }
    const result = await Diagnostics.History(
      action,
      action === "update" ? days.value : 0,
      action === "update" && paused.value,
    );
    history.value = result;
    days.value = result.days;
    paused.value = result.paused;
    if (action === "clear") notice.value = "Diagnostic history cleared.";
    if (action === "update") notice.value = "Retention saved.";
  } catch {
    error.value =
      action === "reveal"
        ? "Could not show the log. Check access to the app folder and retry."
        : action === "save"
          ? "Could not save. Choose a new JSON file in a writable folder."
          : "Unable to access local diagnostics. Retry after checking available disk space and access to the app folder.";
  } finally {
    busy.value = false;
  }
}
onMounted(() => void run("status"));
</script>

<template>
  <section
    class="max-w-2xl space-y-6 text-sm text-foreground"
    aria-label="Local diagnostics"
    :aria-busy="busy"
  >
    <div
      class="space-y-2 rounded-lg border border-border/70 bg-surface-muted/50 p-4"
    >
      <h3 class="font-semibold">Local history</h3>
      <template v-if="history?.available">
        <p>
          {{ history.events.toLocaleString() }} events ·
          {{ history.observations.toLocaleString() }} observations ·
          {{ (history.bytes / 1048576).toFixed(2) }} MiB allocated
        </p>
        <p class="text-subtle-foreground">
          Summaries up to {{ history.days }}
          {{ history.days === 1 ? "day" : "days" }} · Event detail up to
          {{ Math.min(7, history.days) }} d · Trace links up to
          {{ Math.min(3, history.days) }} d
        </p>
        <p v-if="history.degraded || history.dropped">
          Some data may be missing. Dropped events this session
          {{ history.dropped.toLocaleString() }}.
        </p>
      </template>
      <p v-else-if="history">
        Storage unavailable. Only recent events in memory can be previewed.
      </p>
      <div
        v-if="history?.logAvailable"
        class="flex flex-wrap items-center gap-3"
      >
        <span
          >{{ history.logFiles }}
          {{ history.logFiles === 1 ? "local log" : "local logs" }} ·
          {{ (history.logBytes / 1048576).toFixed(2) }} MiB · Up to four files
          of 5 MiB each</span
        >
        <AppButton
          size="sm"
          :disabled="busy || !!confirm"
          @click="run('reveal')"
          >Show log in folder</AppButton
        >
      </div>
      <p v-else-if="history" class="text-xs text-muted-foreground">
        Local log files unavailable. Check folder access and free space.
      </p>
      <p v-if="error" role="alert" class="text-danger-foreground">
        {{ error }}
      </p>
      <p role="status">{{ busy ? "Working…" : notice }}</p>
      <AppButton
        v-if="error || !history?.available"
        size="sm"
        :disabled="busy"
        @click="run('retry')"
        >Retry access</AppButton
      >
      <AppButton
        v-else
        size="sm"
        :disabled="busy || !!confirm"
        @click="run('status')"
        >Refresh</AppButton
      >
    </div>
    <fieldset
      v-if="history?.available"
      class="space-y-3"
      :disabled="busy || !!confirm"
    >
      <legend class="font-semibold">Retention</legend>
      <label class="flex items-center gap-3"
        >Keep summaries
        <select
          v-model.number="days"
          class="rounded border border-border bg-surface px-2 py-1"
        >
          <option :value="1">1 day</option>
          <option :value="7">7 days</option>
          <option :value="30">30 days</option>
        </select>
      </label>
      <label class="flex items-center gap-2"
        ><input type="checkbox" v-model="paused" />Pause new event detail</label
      >
      <p class="text-subtle-foreground">
        Summary counts and rotating logs continue when detail is paused.
      </p>
      <div class="flex flex-wrap gap-2">
        <AppButton size="sm" variant="accent" @click="run('update')"
          >Apply retention</AppButton
        >
        <AppButton size="sm" @click="run('clear')">Clear history</AppButton>
      </div>
    </fieldset>
    <div v-if="confirm" class="space-y-2" role="alert">
      <p>
        {{
          confirm === "clear"
            ? "Permanently clear event detail, traces and summaries?"
            : "Permanently delete history older than the new limit?"
        }}
        Conversations, settings and separate rotating logs stay in place.
        Cleared database space is reused.
      </p>
      <div class="flex gap-2">
        <AppButton size="sm" @click="confirm = undefined">Cancel</AppButton>
        <AppButton size="sm" variant="danger" @click="run(confirm)">{{
          confirm === "clear" ? "Confirm clear" : "Confirm shorter retention"
        }}</AppButton>
      </div>
    </div>
    <fieldset
      v-if="history"
      :disabled="busy || !!confirm"
      class="space-y-3 border-t border-border/70 pt-3"
    >
      <legend class="font-semibold">Support report</legend>
      <p>
        Review up to 100 recent events with temporary identifiers. The report
        includes times, usage and outcomes. It stays on this device until you
        share it.
      </p>
      <div class="flex flex-wrap gap-3">
        <label class="flex items-center gap-3"
          >Report period
          <select
            v-model="period"
            class="rounded border border-border bg-surface px-2 py-1"
            @change="preview = notice = ''"
          >
            <option value="1h">Last hour</option>
            <option value="24h">Last 24 hours</option>
            <option value="7d">Last 7 days</option>
          </select>
        </label>
        <AppButton size="sm" @click="run('preview')">Preview report</AppButton>
      </div>
      <template v-if="preview">
        <pre
          tabindex="0"
          aria-label="Report preview"
          class="max-h-64 overflow-auto rounded border border-border/70 bg-surface-muted/50 p-3 text-xs"
          >{{ preview }}</pre
        >
        <AppButton size="sm" variant="accent" @click="run('save')"
          >Save report…</AppButton
        >
      </template>
    </fieldset>
  </section>
</template>
