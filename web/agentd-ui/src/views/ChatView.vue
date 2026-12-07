<template>
  <div class="chat-modern flex h-full min-h-0 flex-1 overflow-hidden">
    <Teleport to="#chat-session-panel-host">
      <ChatSessionPanel :model="sessionPanel" />
    </Teleport>

    <section class="chat-grid grid h-full min-h-0 flex-1 gap-0 overflow-hidden">
      <section
        class="chat-pane relative flex h-full min-h-0 flex-col overflow-hidden"
      >
        <ChatHeaderPanel :model="headerPanel">
          <template #terminal>
            <button
              v-if="terminalBridge"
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
        <ChatTerminalDock
          v-if="terminalOpen && terminalBridge && headerPanel.activeSession"
          :key="headerPanel.activeSession.id"
          :chat="headerPanel.activeSession.id"
          :bridge="terminalBridge"
          :scroll-positions="terminalScrollPositions"
          @hide="terminalOpen = false"
          @attach="attachSelection"
        />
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

      <ChatParticipantsPanel :model="participantsPanel" />
    </section>

    <ChatModals :model="modals" />
  </div>
</template>

<script setup lang="ts">
import { defineAsyncComponent, ref, watch } from "vue";
import { desktopTerminalBridge } from "@/lib/desktopTerminal";
import "highlight.js/styles/github-dark-dimmed.css";
import "@/components/chat/chat.css";
import ChatApprovalDock from "@/components/chat/ChatApprovalDock.vue";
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
const terminalBridge = desktopTerminalBridge();
const terminalOpen = ref(false);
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
