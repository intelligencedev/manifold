<template>
  <div class="chat-modern flex h-full min-h-0 flex-1 overflow-hidden">
    <!-- Leaving setup mounts the sidebar and this view together, so wait for
         the sidebar before looking up its host. -->
    <Teleport defer to="#chat-session-panel-host">
      <ChatSessionPanel :model="sessionPanel" />
    </Teleport>

    <section
      ref="grid"
      class="chat-grid flex h-full min-h-0 min-w-0 flex-1 overflow-hidden"
      :class="{
        'with-artifact': !archive && artifactOpen,
        'with-terminal': !archive && terminalOpen && !artifactOpen,
        'with-inspector':
          !archive && inspectorOpen && !terminalOpen && !artifactOpen,
      }"
    >
      <section
        class="chat-pane relative flex h-full min-h-0 flex-col overflow-hidden"
      >
        <div v-if="archive" class="flex items-center justify-between border-b border-border p-3 text-sm">
          <RouterLink class="text-accent" :to="{ name: 'pulse' }">Scheduled tasks and results</RouterLink>
          <AppButton size="xs" :disabled="clearing || !chat.activeMessages.length" @click="clearHistory">Clear old Pulse history…</AppButton>
        </div>
        <ChatHeaderPanel v-else :model="headerPanel">
          <template #actions>
            <AppButton v-if="headerPanel.activeSession" size="xs" variant="ghost"
              :disabled="clearing || chat.isStreaming || !chat.activeMessages.length"
              @click="clearHistory">Clear context…</AppButton>
            <AppButton
              size="xs"
              variant="ghost"
              :aria-expanded="showTimeline"
              @click="timelineOverride = !showTimeline"
            >
              Timeline
              <span
                v-if="timelinePanel.cockpitTimelineLanes.length"
                class="text-subtle-foreground"
                >{{ timelinePanel.cockpitTimelineLanes.length }}</span
              >
            </AppButton>
            <AppButton
              size="xs"
              :pressed="inspectorOpen && !terminalOpen"
              :aria-expanded="inspectorOpen && !terminalOpen"
              @click="toggleInspector"
            >
              Run details
            </AppButton>
          </template>
          <template #terminal>
            <ChatDesktop
              :dock="desktopDock"
              :allowed="headerPanel.desktopAllowed"
              v-if="hasTerminal && headerPanel.activeSession"
              :key="headerPanel.activeSession.id"
              :chat="headerPanel.activeSession.id"
            />
            <ChatBrowserControls
              v-if="headerPanel.activeSession"
              :chat="headerPanel.activeSession.id"
              :project="headerPanel.selectedProjectId"
              :saving="headerPanel.projectSaving"
              :chrome-only="composerPanel.chromeOnly"
              @update:chrome-only="composerPanel.setChromeOnly"
            />
            <button
              v-if="hasTerminal"
              class="rounded border border-border px-2 py-1 text-xs"
              :disabled="
                !headerPanel.activeSession?.id || headerPanel.projectSaving
              "
              :aria-expanded="terminalOpen"
              @click="terminalOpen = !terminalOpen"
            >
              <span aria-hidden="true">›_</span> Terminal
            </button>
          </template>
        </ChatHeaderPanel>
        <Transition name="chat-drawer-down">
          <ChatTimelinePanel v-show="!archive && showTimeline" :model="timelinePanel" />
        </Transition>
        <p v-if="clearError" class="p-2 text-sm text-danger" role="alert">{{ clearError }}</p>
        <ChatTranscript :read-only="archive" @inspect="openInspector" :model="transcript" />
        <ChatApprovalDock v-if="!archive"
          :pending="transcript.pendingInputRequests"
          :model="transcript"
        />
        <div ref="desktopDock" class="shrink-0 empty:hidden" />
        <ChatComposerPanel v-if="!archive && !clearing"
          :context-percent="sessionPanel.cockpitContextPercent"
          :context-label="sessionPanel.cockpitContextLabel"
          :model="composerPanel"
        />
        <ContextInspectorDrawer
          :open="contextInspector.open.value"
          :loading="contextInspector.loading.value"
          :context-loading="contextInspector.contextLoading.value"
          :requests="contextInspector.requests.value"
          :selected-request-id="contextInspector.selectedRequestId.value"
          :selected-context="contextInspector.selectedContext.value"
          :error="contextInspector.error.value"
          @close="contextInspector.close"
          @select-request="contextInspector.selectRequest"
        />
      </section>

      <div
        class="chat-side-dock"
        :class="{
          'is-open': sideDockOpen,
          'is-resizing': isResizingDock,
          'is-artifact': !archive && artifactOpen,
        }"
        :style="{ '--dock-width': sideDockWidth }"
      >
        <div
          v-if="sideDockOpen"
          class="terminal-divider"
          :class="{ 'inspector-divider': !terminalOpen && !artifactOpen }"
          role="separator"
          tabindex="0"
          :aria-label="
            artifactOpen
              ? 'Artifact pane width'
              : terminalOpen
                ? 'Terminal pane width'
                : 'Run details width'
          "
          :aria-controls="
            artifactOpen
              ? 'chat-artifact-pane'
              : terminalOpen
                ? 'chat-terminal'
                : 'chat-inspector'
          "
          aria-orientation="vertical"
          :aria-valuenow="panelWidth"
          :aria-valuemin="artifactOpen ? 28 : terminalOpen ? 25 : 20"
          :aria-valuemax="artifactOpen ? 68 : terminalOpen ? 62 : 45"
          @pointerdown="startResize"
          @pointermove="resize"
          @pointerup="finishResize"
          @pointercancel="finishResize"
          @keydown.left.prevent="setWidth(panelWidth + 2)"
          @keydown.right.prevent="setWidth(panelWidth - 2)"
        />
        <div class="chat-side-dock-body">
          <ChatArtifactPane
            v-if="!archive && artifactOpen"
            :artifact="artifactStore.active"
            @close="artifactStore.closeArtifact()"
          />
          <ChatTerminalDock
            v-else-if="
              !archive &&
              terminalOpen &&
              hasTerminal &&
              headerPanel.activeSession
            "
            :key="`terminal-${headerPanel.activeSession.id}`"
            :chat="headerPanel.activeSession.id"
            :scroll-positions="terminalScrollPositions"
            @hide="terminalOpen = false"
            @attach="attachSelection"
          />
          <ChatParticipantsPanel
            v-show="!archive && !artifactOpen && !terminalOpen && inspectorOpen"
            id="chat-inspector"
            :model="participantsPanel"
            @close="inspectorOpen = false"
          />
        </div>
      </div>
    </section>

    <ChatModals :model="modals" />
  </div>
</template>

<script setup lang="ts">
import { clearChatContext } from "@/api/chat";
import { useChatStore } from "@/stores/chat";
import { confirmDialog } from "@/composables/dialogs";
import AppButton from "@/components/ui/AppButton.vue";
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useArtifactStore } from "@/stores/artifacts";
import ChatArtifactPane from "@/components/chat/ChatArtifactPane.vue";
import { isDesktop } from "@/lib/native";
import "highlight.js/styles/github-dark-dimmed.css";
import "@/components/chat/chat.css";
import ChatApprovalDock from "@/components/chat/ChatApprovalDock.vue";
import ChatDesktop from "@/components/chat/ChatDesktop.vue";
import ChatBrowserControls from "@/components/chat/ChatBrowserControls.vue";
import ChatComposerPanel from "@/components/chat/ChatComposerPanel.vue";
import ContextInspectorDrawer from "@/components/chat/ContextInspectorDrawer.vue";
import ChatHeaderPanel from "@/components/chat/ChatHeaderPanel.vue";
import ChatModals from "@/components/chat/ChatModals.vue";
import ChatParticipantsPanel from "@/components/chat/ChatParticipantsPanel";
import ChatSessionPanel from "@/components/chat/ChatSessionPanel.vue";
import ChatTimelinePanel from "@/components/chat/ChatTimelinePanel.vue";
import ChatTranscript from "@/components/chat/ChatTranscript.vue";
import { useChatViewController } from "@/composables/chat/useChatViewController";

const ChatTerminalDock = defineAsyncComponent(
  () => import("@/components/chat/ChatTerminalDock.vue"),
);
const hasTerminal = isDesktop();
const desktopDock = ref<HTMLElement>();
const artifactStore = useArtifactStore();
const artifactOpen = computed(
  () => artifactStore.open && Boolean(artifactStore.active),
);
const artifactWidth = ref(46);

onMounted(() => {
  artifactStore.setHostAvailable(true);
});
onBeforeUnmount(() => {
  artifactStore.setHostAvailable(false);
  artifactStore.closeArtifact();
});

const terminalOpen = ref(false);
const inspectorOpen = ref(window.innerWidth > 1320);
const timelineOverride = ref<boolean>();
function openInspector() {
  artifactStore.closeArtifact();
  terminalOpen.value = false;
  inspectorOpen.value = true;
}
function toggleInspector() {
  if (terminalOpen.value || artifactOpen.value) openInspector();
  else inspectorOpen.value = !inspectorOpen.value;
}
const grid = ref<HTMLElement>();
const widthKey = "manifold.chat.terminalWidth";
const storedWidth = Number(localStorage.getItem(widthKey));
const terminalWidth = ref(
  storedWidth >= 25 && storedWidth <= 62 ? storedWidth : 40,
);

const inspectorWidth = ref(27);
const isResizingDock = ref(false);
const sideDockOpen = computed(
  () =>
    !archive.value &&
    (artifactOpen.value || terminalOpen.value || inspectorOpen.value),
);
const sideDockWidth = computed(() => {
  if (archive.value) return "0px";
  if (artifactOpen.value) return `max(320px, ${artifactWidth.value}%)`;
  if (terminalOpen.value) return `${terminalWidth.value}%`;
  if (inspectorOpen.value) return `max(240px, ${inspectorWidth.value}%)`;
  return "0px";
});
const panelWidth = computed(() =>
  artifactOpen.value
    ? artifactWidth.value
    : terminalOpen.value
      ? terminalWidth.value
      : inspectorWidth.value,
);
function setWidth(percent: number) {
  if (artifactOpen.value) {
    artifactWidth.value = Math.round(Math.max(28, Math.min(68, percent)));
    return;
  }
  if (!terminalOpen.value) {
    inspectorWidth.value = Math.round(Math.max(20, Math.min(45, percent)));
    return;
  }
  terminalWidth.value = Math.round(Math.max(25, Math.min(62, percent)));
  localStorage.setItem(widthKey, String(terminalWidth.value));
}
function startResize(event: PointerEvent) {
  if (event.button !== 0) return;
  const handle = event.currentTarget as HTMLElement;
  handle.setPointerCapture(event.pointerId);
  isResizingDock.value = true;
  event.preventDefault();
  handle.focus();
}
function resize(event: PointerEvent) {
  const handle = event.currentTarget as HTMLElement;
  const rect = grid.value?.getBoundingClientRect();
  if (rect?.width && handle.hasPointerCapture(event.pointerId)) {
    setWidth((100 * (rect.right - event.clientX)) / rect.width);
  }
}
function finishResize(event: PointerEvent) {
  isResizingDock.value = false;
  (event.currentTarget as HTMLElement).releasePointerCapture(event.pointerId);
}

const terminalScrollPositions = new Map<string, number>();

const {
  sessionPanel,
  headerPanel,
  timelinePanel,
  transcript,
  contextInspector,
  composerPanel,
  participantsPanel,
  modals,
} = useChatViewController();
const chat = useChatStore();
const archive = computed(() => chat.activeSession?.kind === "pulse");
const clearing = ref(false);
const clearError = ref("");
async function clearHistory() {
  const session = chat.activeSession;
  if (!session || clearing.value || chat.isStreaming) return;
  const pulse = session.kind === "pulse";
  const confirmed = await confirmDialog(
    pulse
      ? "Permanently delete the archived Pulse messages? Scheduled runs and projects are kept."
      : "Start fresh in this chat? Earlier messages stay visible, but future turns skip them and their summary. Saved memories and project files are kept.",
    {
      title: pulse ? "Clear old Pulse history?" : "Clear chat context?",
      confirmLabel: pulse ? "Clear history" : "Clear context",
      destructive: pulse,
    },
  );
  if (!confirmed || chat.activeSessionId !== session.id || chat.isStreaming || clearing.value) return;
  clearing.value = true;
  clearError.value = "";
  try {
    await clearChatContext(session.id, pulse);
    chat.clearSummaryEvent(session.id);
    chat.clearThoughtSummaries(session.id);
    if (pulse) await chat.refreshPulseSession();
    else await chat.loadMessagesFromServer(session.id, { force: true });
  } catch {
    clearError.value = "Could not confirm the change. Reload this chat to check its history.";
  } finally {
    clearing.value = false;
  }
}
const showTimeline = computed(
  () =>
    timelineOverride.value ??
    timelinePanel.value.cockpitTimelineLanes.length > 1,
);
watch(
  () => headerPanel.value.activeSession?.id,
  (_, previous) => {
    clearError.value = "";
    if (previous) timelineOverride.value = undefined;
  },
);

watch(
  [
    () => headerPanel.value.activeSession?.id,
    () => headerPanel.value.selectedProjectId,
  ],
  () => {
    terminalOpen.value = false;
  },
);
function attachSelection(selection: string) {
  const panel = composerPanel.value;
  const quote = selection
    .split(/\r?\n/)
    .map((line) => "> " + line)
    .join("\n");
  panel.setDraftValue([panel.draft, quote].filter(Boolean).join("\n\n") + "\n");
}
</script>

<style scoped>
.with-terminal :deep([aria-label="Conversation settings"]) {
  flex-wrap: wrap;
}
.with-terminal :deep(.chat-pane-header) {
  align-content: flex-start;
}
.with-terminal :deep(.chat-pane-header > div) {
  min-width: 0;
  max-width: 100%;
}
.terminal-divider {
  flex: 0 0 8px;
  width: 8px;
  height: 100%;
  cursor: col-resize;
  touch-action: none;
  user-select: none;
  background: linear-gradient(
    to right,
    transparent 3px,
    rgb(var(--color-border)) 3px 4px,
    transparent 4px
  );
}
.terminal-divider:hover,
.terminal-divider:focus-visible,
.terminal-divider:active {
  background-color: rgb(var(--color-accent) / 0.3);
}
</style>
