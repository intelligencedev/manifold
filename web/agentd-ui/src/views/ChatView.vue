<template>
  <div class="chat-modern flex h-full min-h-0 flex-1 overflow-hidden">
    <Teleport to="#chat-session-panel-host">
      <ChatSessionPanel :model="sessionPanel" />
    </Teleport>

    <section
      ref="grid"
      class="chat-grid grid h-full min-h-0 min-w-0 flex-1 gap-0 overflow-hidden"
      :class="{ 'with-terminal': terminalOpen }"
      :style="{ '--terminal-width': terminalWidth + '%' }"
    >
      <section
        class="chat-pane relative flex h-full min-h-0 flex-col overflow-hidden"
      >
        <ChatHeaderPanel :model="headerPanel">
          <template #terminal>
            <ChatBrowser
              v-if="headerPanel.activeSession"
              :key="'chrome-' + headerPanel.activeSession.id"
              chrome
              :chrome-only="composerPanel.chromeOnly"
              @update:chrome-only="composerPanel.setChromeOnly"
              :chat="headerPanel.activeSession.id"
              :disabled="headerPanel.projectSaving"
            />
            <ChatSafari
              v-if="headerPanel.activeSession"
              :key="'safari-' + headerPanel.activeSession.id"
              :chat="headerPanel.activeSession.id"
              :disabled="headerPanel.projectSaving"
            />
            <ChatBrowser
              v-if="headerPanel.activeSession"
              :key="headerPanel.activeSession.id"
              :chat="headerPanel.activeSession.id"
              :disabled="headerPanel.projectSaving"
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
        <ChatTimelinePanel :model="timelinePanel" />
        <ChatTranscript :model="transcript" />
        <ChatApprovalDock
          :pending="transcript.pendingInputRequests"
          :model="transcript"
        />
        <ChatComposerPanel :model="composerPanel" />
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

      <template v-if="terminalOpen">
        <div
          class="terminal-divider"
          role="separator"
          tabindex="0"
          aria-label="Terminal pane width"
          aria-controls="chat-terminal"
          aria-orientation="vertical"
          :aria-valuenow="terminalWidth"
          :aria-valuemin="25"
          :aria-valuemax="62"
          @pointerdown="startResize"
          @pointermove="resize"
          @pointerup="finishResize"
          @pointercancel="finishResize"
          @keydown.left.prevent="setWidth(terminalWidth + 2)"
          @keydown.right.prevent="setWidth(terminalWidth - 2)"
        />
        <ChatTerminalDock
          v-if="hasTerminal && headerPanel.activeSession"
          :key="headerPanel.activeSession.id"
          :chat="headerPanel.activeSession.id"
          :scroll-positions="terminalScrollPositions"
          @hide="terminalOpen = false"
          @attach="attachSelection"
        />
      </template>
      <ChatParticipantsPanel v-else :model="participantsPanel" />
    </section>

    <ChatModals :model="modals" />
  </div>
</template>

<script setup lang="ts">
import { defineAsyncComponent, ref, watch } from "vue";
import { isDesktop } from "@/lib/native";
import "highlight.js/styles/github-dark-dimmed.css";
import "@/components/chat/chat.css";
import ChatApprovalDock from "@/components/chat/ChatApprovalDock.vue";
import ChatSafari from "@/components/chat/ChatSafari.vue";
import ChatBrowser from "@/components/chat/ChatBrowser.vue";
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
const grid = ref<HTMLElement>();
const widthKey = "manifold.chat.terminalWidth";
const storedWidth = Number(localStorage.getItem(widthKey));
const terminalWidth = ref(
  storedWidth >= 25 && storedWidth <= 62 ? storedWidth : 40,
);

function setWidth(percent: number) {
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
