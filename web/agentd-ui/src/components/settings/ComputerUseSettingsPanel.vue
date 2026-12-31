<template>
  <section
    class="max-w-xl space-y-4"
    aria-labelledby="computer-use-settings-heading"
  >
    <h2 id="computer-use-settings-heading" class="font-semibold">
      Computer use
    </h2>
    <p v-if="!desktop" class="text-sm text-muted-foreground">
      Computer use flags are managed in the Manifold desktop app.
    </p>
    <template v-else>
      <p v-if="error" role="alert" class="text-sm text-danger">{{ error }}</p>
      <p v-if="conflictNotice" role="alert" class="text-sm text-amber-500">
        {{ conflictNotice }}
      </p>
      <div
        v-if="state?.restartRequired"
        role="status"
        class="flex flex-wrap items-center gap-3 rounded-md border border-amber-500/40 bg-amber-500/10 p-3 text-sm"
      >
        <span>
          Restart Manifold to apply the Computer Use enable/disable change.
        </span>
        <RestartNowButton />
      </div>

      <fieldset v-if="form" :disabled="busy" class="space-y-3 text-sm">
        <legend class="text-xs text-muted-foreground">
          Settings are saved to your local profile. Foreground watch mode,
          virtual display isolation, and self-control apply immediately to new
          desktop operations.
        </legend>

        <label class="flex items-start gap-2">
          <input
            v-model="form.enabled"
            type="checkbox"
            class="mt-1"
          />
          <span>
            <strong>Enable Computer Use</strong>
            <span class="block text-xs text-muted-foreground">
              Enables the embedded driver, desktop control tool, and emergency
              stop shortcut (⌃⌥⌘ Esc). <em>Requires restart.</em>
            </span>
          </span>
        </label>

        <label class="flex items-start gap-2">
          <input
            v-model="form.foreground"
            type="checkbox"
            class="mt-1"
            @change="onForegroundToggle"
          />
          <span>
            <strong>Foreground watch mode</strong>
            <span class="block text-xs text-muted-foreground">
              Calls <code>bring_to_front</code> once when binding a window so
              you can watch it while input delivery stays in the background.
              Mutually exclusive with virtual display isolation.
            </span>
          </span>
        </label>

        <label class="flex items-start gap-2">
          <input
            v-model="form.virtualDisplay"
            type="checkbox"
            class="mt-1"
            @change="onVirtualDisplayToggle"
          />
          <span>
            <strong>Virtual display isolation</strong>
            <span class="block text-xs text-muted-foreground">
              Moves target windows onto a session-scoped off-screen display
              (<code>agent_display</code> + <code>set_window_frame</code>).
              Mutually exclusive with foreground watch mode.
            </span>
          </span>
        </label>

        <label class="flex items-start gap-2">
          <input
            v-model="form.allowSelf"
            type="checkbox"
            class="mt-1"
          />
          <span>
            <strong>Allow self-control</strong>
            <span class="block text-xs text-muted-foreground">
              Permits Manifold to drive itself (including its own process). Keep
              off unless intentionally testing self-automation.
            </span>
          </span>
        </label>

        <div class="space-y-2">
          <label class="flex items-center gap-2">
            <input v-model="form.decisionsFirst" type="checkbox" @change="form.decisionsFirst && (form.decisionsShadow = false)" />
            <strong>Use Decisions first for clicks</strong>
          </label>
          <label class="flex items-center gap-2">
            <input v-model="form.decisionsShadow" type="checkbox" :disabled="form.decisionsFirst" />
            Compare Decisions with Vision without acting on its suggestions
          </label>
          <p class="text-xs text-muted-foreground">
            Both options send the goal, window title, recent actions and visible control
            labels, values and short display readouts to your Decisions endpoint. It receives screenshots only
            if you choose so below. Active mode takes precedence over comparison mode.
          </p>
          <label class="flex items-center gap-2">
            What Decisions sees
            <select
              v-model="form.decisionsView"
              class="rounded border bg-background px-2 py-1"
              :disabled="!form.decisionsFirst && !form.decisionsShadow"
            >
              <option value="">Text only</option>
              <option value="screenshot">Text and the current screenshot</option>
              <option value="video">Text and a recording of the last 4 screens</option>
            </select>
          </label>
          <p class="text-xs text-muted-foreground">
            Screenshots and recordings show everything in the app's window and go to your Decisions
            endpoint. OpenAI's own Decisions service gets text only. A screenshot suits small text, because
            some models shrink recordings.
          </p>
        </div>

        <div class="space-y-1.5">
          <label class="flex flex-wrap items-center gap-2">
            <strong>Vision model</strong>
            <select
              v-model="visionProfileId"
              aria-label="Desktop vision model"
              class="rounded border bg-background px-2 py-1"
            >
              <option value="">Active chat agent (default)</option>
              <option
                v-for="prof in omniProfiles"
                :key="prof.id"
                :value="prof.id"
              >
                {{ prof.name }} ({{ prof.endpoint }})
              </option>
            </select>
          </label>
          <p class="text-xs text-muted-foreground">
            Optionally route Computer Use vision steps to a configured
            <code>llama.cpp-omni</code> Realtime profile (turn-based mode, TTS
            off) to benchmark multimodal speed. Applies immediately; avoid
            running a live Realtime voice call on the same single-session server
            at the same time.
          </p>
        </div>

        <label class="flex items-start gap-2">
          <input
            v-model="form.dryRun"
            type="checkbox"
            class="mt-1"
          />
          <span>
            <strong>Visual dry-run preview</strong>
            <span class="block text-xs text-muted-foreground">
              Draws click rings and stroke paths on a click-through on-screen
              overlay without dispatching OS input. Applies immediately.
            </span>
          </span>
        </label>

        <p v-if="autoResolved" class="text-xs text-amber-500">
          {{ autoResolved }}
        </p>

        <div class="flex items-center gap-3 pt-1">
          <AppButton
            size="sm"
            variant="accent"
            :disabled="busy || (form.foreground && form.virtualDisplay)"
            @click="save"
          >
            {{ busy ? "Saving…" : "Save computer use settings" }}
          </AppButton>
          <span v-if="savedMessage" role="status" class="text-xs text-muted-foreground">
            {{ savedMessage }}
          </span>
        </div>
      </fieldset>
      <ScreenAccess v-if="form?.enabled" />
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import AppButton from "@/components/ui/AppButton.vue";
import ScreenAccess from "./ScreenAccess.vue";
import RestartNowButton from "@/components/settings/RestartNowButton.vue";
import { ComputerUse, isDesktop } from "@/lib/native";
import {
  fetchRealtimeSettings,
  type RealtimeProfile,
} from "@/api/realtimeNative";

interface ComputerUseSettings {
  enabled: boolean;
  foreground: boolean;
  virtualDisplay: boolean;
  allowSelf: boolean;
  decisionsFirst: boolean;
  decisionsShadow: boolean;
  decisionsView: "" | "screenshot" | "video";
  visionProfileId?: string;
  dryRun: boolean;
}

interface ComputerUseSettingsState {
  saved: ComputerUseSettings;
  runningEnabled: boolean;
  restartRequired: boolean;
  conflict?: string;
}

const desktop = isDesktop();
const state = ref<ComputerUseSettingsState>();
const form = ref<ComputerUseSettings>();
const omniProfiles = ref<RealtimeProfile[]>([]);
const busy = ref(false);
const error = ref("");
const conflictNotice = ref("");
const autoResolved = ref("");
const savedMessage = ref("");

const visionProfileId = computed({
  get: () => form.value?.visionProfileId ?? "",
  set: (val: string) => {
    if (!form.value) return;
    if (val) {
      form.value.visionProfileId = val;
    } else {
      delete form.value.visionProfileId;
    }
  },
});

function onForegroundToggle() {
  if (form.value?.foreground && form.value.virtualDisplay) {
    form.value.virtualDisplay = false;
    autoResolved.value =
      "Disabled Virtual display isolation because Foreground watch mode cannot be active at the same time.";
  } else {
    autoResolved.value = "";
  }
}

function onVirtualDisplayToggle() {
  if (form.value?.virtualDisplay && form.value.foreground) {
    form.value.foreground = false;
    autoResolved.value =
      "Disabled Foreground watch mode because Virtual display isolation cannot be active at the same time.";
  } else {
    autoResolved.value = "";
  }
}

async function load() {
  if (!desktop) return;
  busy.value = true;
  error.value = "";
  try {
    const [res, realtimeRes] = await Promise.all([
      ComputerUse.GetSettings() as Promise<ComputerUseSettingsState>,
      fetchRealtimeSettings().catch(() => null),
    ]);
    state.value = res;
    form.value = { ...res.saved };
    conflictNotice.value = res.conflict ?? "";
    omniProfiles.value = (realtimeRes?.config?.profiles ?? []).filter(
      (p) => p.adapter === "llamacpp_omni" && Boolean(p.endpoint?.trim()),
    );
  } catch {
    error.value = "Could not load computer use settings.";
  } finally {
    busy.value = false;
  }
}

async function save() {
  if (!desktop || !form.value || busy.value) return;
  if (form.value.foreground && form.value.virtualDisplay) {
    error.value =
      "Foreground watch mode and virtual display isolation cannot both be enabled.";
    return;
  }
  busy.value = true;
  error.value = "";
  savedMessage.value = "";
  autoResolved.value = "";
  try {
    const res = (await ComputerUse.SaveSettings(
      form.value,
    )) as ComputerUseSettingsState;
    state.value = res;
    form.value = { ...res.saved };
    conflictNotice.value = res.conflict ?? "";
    savedMessage.value = res.restartRequired
      ? "Saved. Restart required for enable/disable change."
      : "Saved and applied.";
  } catch (err) {
    error.value =
      err instanceof Error && err.message
        ? err.message
        : "Could not save computer use settings.";
  } finally {
    busy.value = false;
  }
}

onMounted(load);
</script>
