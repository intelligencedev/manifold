<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { ComputerUse } from "@/lib/native";
import AppButton from "@/components/ui/AppButton.vue";

const props = defineProps<{
  chat: string;
  dock?: HTMLElement;
  allowed?: boolean;
}>();
const panel = ref<HTMLDialogElement>();
const state = ref<Awaited<ReturnType<typeof ComputerUse.Status>>>();
const dismissed = ref<string>();
const problem = computed(() => {
  const status = state.value;
  if (!status || (!status.Active && dismissed.value === status.Operation))
    return "";
  if (status.Phase === "needs permission")
    return "macOS denied control of this app.";
  return status.PictureProblem
    ? "Could not see the app. Check screen access and test capture."
    : "";
});
const error = ref("");
const busy = ref(false);
const request = ref("");
const steerText = ref("");
const steerNotice = ref("");
const now = ref(Date.now());

const remaining = computed(() =>
  Math.max(0, Math.ceil(((state.value?.Expires ?? 0) - now.value) / 1000)),
);

let timer: ReturnType<typeof setTimeout> | undefined;
let disposed = false;
let generation = 0;

function receive(e: Event) {
  const { chat, request: text } = (e as CustomEvent).detail || {};
  if (
    chat !== props.chat ||
    typeof text !== "string" ||
    !state.value?.Ready ||
    state.value.Active ||
    busy.value
  ) {
    return;
  }
  e.preventDefault();
  request.value = text;
  error.value = "";
  open();
}

function startDesktop() {
  const text = request.value.trim();
  if (!text || busy.value) return;
  void act(() =>
    ComputerUse.StartDesktop(props.chat, text, state.value?.Vision ?? "", true),
  );
}

async function sendSteer() {
  const text = steerText.value.trim();
  if (!text || busy.value) return;
  steerNotice.value = "";
  error.value = "";
  try {
    await ComputerUse.Steer(props.chat, text);
    steerText.value = "";
    steerNotice.value = "Queued for next step.";
  } catch {
    error.value = "Could not queue steering instruction.";
  }
}

async function refresh() {
  const ticket = ++generation;
  clearTimeout(timer);
  try {
    const result = await ComputerUse.Status(props.chat);
    if (disposed || ticket !== generation) return;
    state.value = result;
    now.value = Date.now();
    if (!result?.Enabled) return;
    if (result.Active && result.Chat === props.chat && panel.value?.open) {
      panel.value.close();
    }
  } catch {
    if (state.value) {
      error.value =
        "Status unavailable. Use Stop desktop task in the menu bar.";
    }
  }
  if (!disposed && ticket === generation && state.value?.Enabled) {
    timer = setTimeout(
      refresh,
      panel.value?.open || state.value.Active ? 300 : 2000,
    );
  }
}

function open() {
  panel.value?.showModal();
  void refresh();
}

async function act(action: () => Promise<unknown>) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await action();
  } catch {
    error.value =
      "Request refused. Check the app name, task format (App: task), and active chat model.";
  } finally {
    busy.value = false;
    await refresh();
  }
}

onMounted(() => {
  window.addEventListener("manifold:desktop-request", receive);
  void refresh();
});

onUnmounted(() => {
  window.removeEventListener("manifold:desktop-request", receive);
  disposed = true;
  clearTimeout(timer);
  if (state.value?.Active && state.value.Chat === props.chat) {
    void ComputerUse.Stop();
  }
});
</script>

<template>
  <div v-if="state?.Enabled">
    <AppButton size="xs" @click="open">{{
      state.Active ? "Desktop · " + state.Phase : "Desktop"
    }}</AppButton>
    <Teleport :to="dock || 'body'" :disabled="!dock">
      <section
        v-if="state.Chat === chat && (state.Active || problem)"
        class="max-h-[35vh] overflow-auto rounded border border-border bg-surface p-3 text-sm"
        aria-label="Desktop task"
      >
        <p v-if="error" role="alert" class="text-danger">{{ error }}</p>
        <div
          v-if="problem"
          class="flex flex-wrap items-center gap-2"
          role="status"
        >
          <span>{{ problem }}</span>
          <RouterLink
            class="underline"
            :to="{ name: 'settings', query: { section: 'computerUse' } }"
            >Computer Use settings</RouterLink
          >
          <AppButton
            v-if="!state.Active"
            size="xs"
            @click="dismissed = state.Operation"
            >Dismiss</AppButton
          >
        </div>
        <div v-if="state.Active && state.Chat === chat" class="space-y-3">
          <p>
            {{ state.Phase }} · {{ state.Case }} · {{ state.Step }}/{{
              state.Steps
            }}
            steps · {{ Math.max(0, Math.ceil((state.Deadline - now) / 1000)) }}s
            left
          </p>
          <p class="break-all text-xs text-muted-foreground">
            {{ state.Target }}
          </p>
          <div
            v-if="state.Phase === 'waiting' && state.Chat === chat"
            class="space-y-3 rounded border border-border p-3"
          >
            <p class="max-h-32 overflow-auto whitespace-pre-wrap break-words">
              {{ state.Preview }}
            </p>
            <AppButton
              size="sm"
              :disabled="busy || !remaining"
              @click="
                act(() => ComputerUse.Decide(chat, state!.Approval, true))
              "
              >Approve once · {{ remaining }}s</AppButton
            >
            <AppButton
              size="sm"
              class="ml-2"
              @click="
                act(() => ComputerUse.Decide(chat, state!.Approval, false))
              "
              >Deny</AppButton
            >
          </div>
          <form class="flex gap-2" @submit.prevent="sendSteer">
            <input
              v-model="steerText"
              type="text"
              aria-label="Steer active desktop task"
              class="min-w-0 flex-1 rounded border border-border bg-surface px-2 py-1 text-xs"
              placeholder="Steer active task without stopping…"
            />
            <AppButton
              size="xs"
              type="submit"
              :disabled="busy || !steerText.trim()"
              >Steer</AppButton
            >
          </form>
          <p
            v-if="steerNotice"
            role="status"
            class="text-xs text-muted-foreground"
          >
            {{ steerNotice }}
          </p>
          <AppButton size="sm" @click="ComputerUse.Stop()"
            >Stop · ⌃⌥⌘ Esc</AppButton
          >
        </div>
      </section>
    </Teleport>
    <dialog
      ref="panel"
      class="m-auto w-[min(31rem,92vw)] rounded-lg border border-border bg-surface p-5 text-sm text-foreground shadow-xl backdrop:bg-black/40"
      aria-label="Desktop Control"
    >
      <header class="mb-3 flex items-center justify-between">
        <strong>Desktop control</strong>
        <AppButton size="xs" variant="ghost" @click="panel?.close()"
          >Close</AppButton
        >
      </header>

      <p v-if="error" role="alert" class="mb-2 text-red-500">{{ error }}</p>

      <p aria-live="polite" class="mb-2 text-muted-foreground">
        {{ state.Phase }}
        <span v-if="
            (state.Verified ||
              state.Phase === 'unverified' ||
              state.Phase === 'previewed') &&
            state.Case
          ">
          · {{ state.Case }} ({{ state.Step }} steps)
        </span>
      </p>

      <p
        v-if="(state.Plans || state.SelectorCalls || state.SelectorFallback) && state.Chat === chat"
        class="mb-3 text-xs text-muted-foreground"
      >
        Steps {{ state.Step }} · Vision calls {{ state.Plans }} · Images
        {{ state.Images }}
        <span v-if="state.SelectorCalls || state.SelectorFallback">
          · Decisions calls {{ state.SelectorCalls }} · Clicks {{ state.SelectorClicks }}
          <span v-if="state.SelectorView && state.SelectorView !== 'text'">· Sees {{ state.SelectorView }}</span>
          <span v-if="state.SelectorAnswers">· Agreed {{ state.SelectorAgreed }} of {{ state.SelectorAnswers }}</span>
          <span v-if="state.SelectorMs">· Decisions {{ state.SelectorMs }} ms</span>
          <span v-if="state.PlannerMs">· Vision {{ state.PlannerMs }} ms</span>
          <span v-if="state.SelectorFallback">· Last handoff {{ state.SelectorFallback.replaceAll("_", " ") }}</span>
        </span>
      </p>

      <p class="mb-2 text-xs text-muted-foreground">
        {{
          allowed
            ? "This agent can control other apps."
            : "Agent desktop control is off. You can still run a task manually."
        }}
      </p>
      <p v-if="state.Missing?.length">
        Allow {{ state.Missing.join(" and ") }} in Settings → Computer Use.
      </p>
      <p v-else-if="!state.Ready">
        Desktop control is locked. Make sure the emergency stop shortcut (⌃⌥⌘
        Esc) is registered.
      </p>

      <p v-else-if="state.Active">A desktop task is running.</p>
      <div v-else class="space-y-3">
        <p class="text-xs text-muted-foreground">
          Enter a task as <code>App: natural language goal</code>. Actions run
          in the background using your active vision-capable chat model.
        </p>
        <textarea
          v-model="request"
          aria-label="Desktop instruction"
          rows="3"
          class="w-full rounded border border-border bg-surface p-2"
          placeholder="Calculator: Calculate 148 * 27"
        />
        <p
          v-if="state.Vision"
          class="break-words text-xs text-muted-foreground"
        >
          Model · {{ state.Vision }}
        </p>
        <p v-else class="text-xs text-muted-foreground">
          Configure a vision-capable chat model to run desktop tasks.
        </p>
        <AppButton
          size="sm"
          :disabled="busy || !request.trim() || !state.Vision"
          @click="startDesktop"
          >Run on Mac</AppButton
        >
      </div>
    </dialog>
  </div>
</template>
