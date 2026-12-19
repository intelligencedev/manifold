<template>
  <aside
    class="chat-session-panel chat-side flex h-full min-h-0 flex-col text-sm text-subtle-foreground"
    aria-label="Conversations"
  >
    <header class="session-column-header">
      <div class="flex items-center gap-2">
        <div class="min-w-0 flex-1">
          <h2 class="chat-panel-kicker">Conversations</h2>
        </div>
        <button
          type="button"
          class="session-icon-button"
          :aria-expanded="model.sessionDropdownOpen"
          aria-label="Select conversations"
          title="Select conversations"
          @click="model.toggleSessionDropdown()"
        >
          ✓
        </button>
        <button
          type="button"
          class="session-icon-button session-icon-button--new gap-1"
          style="width: auto; padding-inline: 0.4rem"
          title="Start a new session"
          aria-label="Start a new session"
          @click="model.createSession()"
        >
          <SolarChatSquareAddBoldIcon class="h-3.5 w-3.5" /> New
        </button>
      </div>

      <div
        v-if="model.sessionDropdownOpen"
        class="mt-2 flex items-center gap-2 border-t border-border pt-2"
        aria-label="Bulk conversation actions"
      >
        <label class="flex min-w-0 flex-1 items-center gap-2 text-[11px]">
          <input
            type="checkbox"
            class="session-checkbox"
            :checked="model.allSessionsChecked"
            @change="model.toggleSelectAll()"
          />
          <span>{{ model.checkedSessionCount || "Select all" }}</span>
        </label>
        <button
          type="button"
          class="session-action-button session-icon-button--danger"
          :disabled="model.checkedSessionCount === 0"
          @click="handleBulkDelete"
        >
          Delete selected
        </button>
      </div>
    </header>

    <div class="session-source-list min-h-0 flex-1 overflow-auto p-2">
      <p
        v-if="model.sessionsLoading"
        class="px-2 py-3 text-xs text-faint-foreground"
      >
        Loading conversations…
      </p>
      <p
        v-else-if="!orderedSessions.length"
        class="px-2 py-3 text-xs text-faint-foreground"
      >
        No conversations yet
      </p>

      <div
        v-for="session in orderedSessions"
        :key="session.id"
        class="conversation-session-row relative group mb-0.5 grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-1 rounded-[var(--r-control)] border px-1 py-1 transition-colors"
        :class="
          session.id === model.activeSessionId
            ? 'border-accent/25 bg-accent/10'
            : 'border-transparent hover:bg-surface-muted'
        "
      >
        <input
          v-if="model.sessionDropdownOpen && session.kind !== 'pulse'"
          type="checkbox"
          class="session-checkbox ml-1"
          :aria-label="`Select conversation ${session.name}`"
          :checked="model.isSessionChecked(session.id)"
          @click.stop="model.toggleSessionChecked(session.id)"
        />
        <span
          v-else
          class="ml-1 h-1.5 w-1.5 rounded-full"
          :class="
            model.sessionIsStreaming(session.id)
              ? 'live-pulse bg-live'
              : model.sessionAwaitingInput(session.id)
                ? 'bg-warning'
                : 'bg-faint-foreground/60'
          "
          aria-hidden="true"
        ></span>

        <input
          v-if="model.renamingSessionId === session.id"
          :ref="model.setRenameInput"
          :value="model.renamingName"
          type="text"
          class="session-conversation-input min-w-0"
          aria-label="Conversation name"
          @input="
            model.setRenamingName(
              ($event.target as HTMLInputElement | null)?.value || '',
            )
          "
          @keyup.enter.prevent="model.commitRename(session.id)"
          @keyup.esc.prevent="model.cancelRename"
          @blur="model.commitRename(session.id)"
        />
        <button
          v-else
          type="button"
          class="min-w-0 px-1 py-1.5 text-left"
          :title="
            [
              session.name,
              session.lastMessagePreview,
              messageCountLabel(session.id),
            ]
              .filter(Boolean)
              .join(' · ')
          "
          :aria-current="
            session.id === model.activeSessionId ? 'page' : undefined
          "
          @click="model.selectSession(session.id)"
          @dblclick="session.kind !== 'pulse' && model.startRename(session)"
        >
          <span class="flex min-w-0 items-center gap-1.5">
            <span
              v-if="session.pinned"
              class="text-[9px] text-accent"
              aria-hidden="true"
              >◆</span
            >
            <strong
              class="min-w-0 flex-1 truncate text-xs font-medium text-foreground"
            >
              {{ session.name }}
            </strong>
          </span>
          <span class="sr-only">
            {{ session.lastMessagePreview || "No messages yet" }}
          </span>
        </button>

        <div class="session-actions flex items-center">
          <span
            class="mr-0.5 whitespace-nowrap font-mono text-[9px] text-faint-foreground"
          >
            {{ messageCountLabel(session.id) }}
          </span>
          <button
            v-if="session.kind !== 'pulse'"
            type="button"
            class="session-icon-button h-6 w-6"
            :title="
              session.pinned
                ? `Unpin conversation ${session.name}`
                : `Pin conversation ${session.name}`
            "
            :aria-label="
              session.pinned
                ? `Unpin conversation ${session.name}`
                : `Pin conversation ${session.name}`
            "
            :aria-pressed="Boolean(session.pinned)"
            :disabled="model.sessionPinPending(session.id)"
            @click="model.toggleSessionPinned(session)"
          >
            <SolarPinBold class="h-3 w-3" />
          </button>
          <button
            v-if="session.kind !== 'pulse'"
            type="button"
            class="session-icon-button session-icon-button--danger h-6 w-6"
            :title="`Delete conversation ${session.name}`"
            :aria-label="`Delete conversation ${session.name}`"
            @click="model.openDeleteSessionDialog(session)"
          >
            <SolarTrashIcon class="h-3 w-3" />
          </button>
        </div>
      </div>
    </div>

    <div v-if="model.activeSession" class="border-t border-border px-3 py-2">
      <div class="flex items-center gap-1">
        <button
          v-if="model.activeSession.kind !== 'pulse'"
          type="button"
          class="session-action-button"
          @click="model.startRename(model.activeSession)"
        >
          Rename
        </button>
        <button
          type="button"
          class="session-action-button"
          @click="model.exportSession(model.activeSession.id)"
        >
          Export
        </button>
        <span class="ml-auto text-xs text-subtle-foreground"
          >{{ model.sessions.length }} total</span
        >
      </div>
    </div>
  </aside>
</template>

<script setup lang="ts">
import { computed } from "vue";
import SolarChatSquareAddBoldIcon from "@/components/icons/SolarChatSquareAddBold.vue";
import SolarPinBold from "@/components/icons/SolarPinBold.vue";
import SolarTrashIcon from "@/components/icons/SolarTrash.vue";
import { sortChatSessions } from "@/stores/chatHelpers";
import type { ChatSessionPanelModel } from "@/composables/chat/useChatViewController";

const props = defineProps<{
  model: ChatSessionPanelModel;
}>();

const orderedSessions = computed(() =>
  sortChatSessions([...props.model.sessions]),
);

function messageCountLabel(sessionId: string) {
  const count = props.model.messageCountFor?.(sessionId) ?? 0;
  return `${count} ${count === 1 ? "msg" : "msgs"}`;
}

function handleBulkDelete() {
  const ids = Array.from(props.model.checkedSessionIds);
  if (!ids.length) return;
  props.model.openBulkDeleteSessionDialog(ids);
  props.model.closeSessionDropdown();
}
</script>

<style scoped>
@media (hover: hover) {
  .conversation-session-row:not(:hover):not(:focus-within) .session-actions {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
}
</style>
