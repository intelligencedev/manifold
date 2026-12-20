<template>
  <div class="chat-modern flex h-full min-h-0 flex-1 overflow-hidden">
    <!-- Leaving setup mounts the sidebar and this view together, so wait for
         the sidebar before looking up its host. -->
    <Teleport defer to="#chat-session-panel-host">
      <ChatSessionPanel :model="sessionPanel" />
    </Teleport>

    <section
      ref="grid"
      class="chat-grid grid h-full min-h-0 min-w-0 flex-1 gap-0 overflow-hidden"
      :class="{
        'with-terminal': terminalOpen,
        'with-inspector': inspectorOpen && !terminalOpen,
      }"
      :style="{
        '--terminal-width': terminalWidth + '%',
        '--inspector-width': inspectorWidth + '%',
      }"
    >
      <section
        class="chat-pane relative flex h-full min-h-0 flex-col overflow-hidden"
      >
        <ChatHeaderPanel :model="headerPanel">
          <template #actions>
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
        <ChatTimelinePanel v-show="showTimeline" :model="timelinePanel" />
        <ChatTranscript @inspect="openInspector" :model="transcript" />
        <ChatApprovalDock
          :pending="transcript.pendingInputRequests"
          :model="transcript"
        />
        <ChatComposerPanel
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
        v-if="terminalOpen || inspectorOpen"
        class="terminal-divider"
        :class="{ 'inspector-divider': !terminalOpen }"
        role="separator"
        tabindex="0"
        :aria-label="terminalOpen ? 'Terminal pane width' : 'Run details width'"
        :aria-controls="terminalOpen ? 'chat-terminal' : 'chat-inspector'"
        aria-orientation="vertical"
        :aria-valuenow="panelWidth"
        :aria-valuemin="terminalOpen ? 25 : 20"
        :aria-valuemax="terminalOpen ? 62 : 45"
        @pointerdown="startResize"
        @pointermove="resize"
        @pointerup="finishResize"
        @pointercancel="finishResize"
        @keydown.left.prevent="setWidth(panelWidth + 2)"
        @keydown.right.prevent="setWidth(panelWidth - 2)"
      />
      <template v-if="terminalOpen">
        <ChatTerminalDock
          v-if="hasTerminal && headerPanel.activeSession"
          :key="headerPanel.activeSession.id"
          :chat="headerPanel.activeSession.id"
          :scroll-positions="terminalScrollPositions"
          @hide="terminalOpen = false"
          @attach="attachSelection"
        />
      </template>
      <ChatParticipantsPanel
        v-else
        v-show="inspectorOpen"
        id="chat-inspector"
        :model="participantsPanel"
        @close="inspectorOpen = false"
      />
    </section>

    <ChatModals :model="modals" />
  </div>
</template>

<script setup lang="ts">
import AppButton from "@/components/ui/AppButton.vue";
import { computed, defineAsyncComponent, ref, watch } from "vue";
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
const terminalOpen = ref(false);
const inspectorOpen = ref(window.innerWidth > 1320);
const timelineOverride = ref<boolean>();
function openInspector() {
  terminalOpen.value = false;
  inspectorOpen.value = true;
}
function toggleInspector() {
  if (terminalOpen.value) openInspector();
  else inspectorOpen.value = !inspectorOpen.value;
}
const grid = ref<HTMLElement>();
const widthKey = "manifold.chat.terminalWidth";
const storedWidth = Number(localStorage.getItem(widthKey));
const terminalWidth = ref(
  storedWidth >= 25 && storedWidth <= 62 ? storedWidth : 40,
);

const inspectorWidth = ref(27);
const panelWidth = computed(() =>
  terminalOpen.value ? terminalWidth.value : inspectorWidth.value,
);
function setWidth(percent: number) {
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
const showTimeline = computed(
  () =>
    timelineOverride.value ??
    timelinePanel.value.cockpitTimelineLanes.length > 1,
);
watch(
  () => headerPanel.value.activeSession?.id,
  (_, previous) => {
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
.chat-grid.with-terminal {
  grid-template-columns: minmax(0, 1fr) 8px minmax(0, var(--terminal-width));
  grid-template-rows: minmax(0, 1fr);
}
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
