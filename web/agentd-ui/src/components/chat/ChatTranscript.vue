<template>
  <div
    ref="messagesPaneEl"
    class="chat-message-scroll flex flex-1 flex-col min-h-0 overflow-y-auto overflow-x-hidden overscroll-contain"
    @scroll="model.handleMessagesScroll"
    @click="model.handleMarkdownClick"
  >
    <div
      class="chat-content-column flex min-h-full flex-1 flex-col space-y-3 px-4 py-3 pb-2 xl:px-5"
    >
      <div
        v-if="model.hasOlderMessages || model.olderMessagesLoading"
        class="flex justify-center pb-1"
      >
        <button
          type="button"
          class="rounded-3 border border-border bg-surface-muted px-3 py-1.5 text-xs text-subtle-foreground transition hover:bg-surface-muted/80 hover:text-foreground disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="model.olderMessagesLoading"
          @click="model.loadOlderMessages"
        >
          {{
            model.olderMessagesLoading ? "Loading..." : "Load older messages"
          }}
        </button>
      </div>
      <p
        v-if="model.olderMessagesError"
        class="pb-1 text-center text-xs text-danger"
      >
        {{ model.olderMessagesError }}
      </p>

      <div
        v-if="!model.chatMessages.length"
        class="flex flex-1 flex-col items-center justify-center gap-2 p-8 text-center text-sm text-muted-foreground"
      >
        <p class="text-xl font-medium text-foreground">
          Hello {{ model.displayUsername }}. Ready to dive in?
        </p>
      </div>

      <div
        v-for="message in model.chatMessages"
        :key="message.id"
        class="group/msg relative w-full"
      >
        <article
          :class="[
            'relative min-w-0',
            message.role === 'user'
              ? 'user-message-card ml-auto max-w-[66%] rounded-lg border px-3.5 py-2.5'
              : 'assistant-message-card py-1 pr-6',
          ]"
        >
          <header class="flex flex-wrap items-center gap-2">
            <template v-if="message.role === 'assistant'">
              <span
                class="rounded-sm border border-accent/30 bg-accent/10 px-2 py-[3px] font-mono text-[11px] text-accent"
              >
                {{ model.agentNameFor(message) }}
              </span>
              <ContextInspectorButton
                :disabled="model.isStreaming || message.streaming"
                @click="model.inspectContext(message.id)"
              />
            </template>
            <span
              v-else
              class="rounded-sm border border-[rgb(var(--line-strong))] bg-surface-muted px-2 py-[3px] font-mono text-[11px] text-muted-foreground"
            >
              {{ model.labelForRole(message.role) }}
            </span>
            <span
              v-if="model.shouldShowResponseTimer(message)"
              class="inline-flex items-center gap-1 rounded-sm border px-2 py-[3px] font-mono text-[11px] tabular-nums"
              :class="
                message.streaming
                  ? 'border-live/30 bg-live/10 text-live'
                  : 'border-border bg-surface-muted text-faint-foreground'
              "
              :title="
                message.streaming ? 'Response time (running)' : 'Response time'
              "
            >
              {{ model.formatDuration(model.responseElapsedMs(message)) }}
            </span>
            <span
              v-if="message.streaming"
              class="flex items-center gap-1 font-mono text-[11px] uppercase tracking-[0.08em] text-live"
            >
              <span class="halo-pulse h-1.5 w-1.5 rounded-full bg-live"></span>
              Streaming
            </span>
            <span
              v-if="message.streaming && model.activeSummaryEvent"
              class="context-summary-warning flex items-center gap-1 font-mono text-[11px] font-medium text-warning"
              :title="`Summarized ${model.activeSummaryEvent.summarizedCount} of ${model.activeSummaryEvent.messageCount} messages (${model.activeSummaryEvent.inputTokens.toLocaleString()} tokens exceeded ${model.activeSummaryEvent.tokenBudget.toLocaleString()} budget)`"
            >
              <span aria-hidden="true">⚠</span>
              Context summarized
              <button
                type="button"
                class="rounded p-0.5 transition hover:bg-warning/20"
                aria-label="Dismiss context summarized warning"
                title="Dismiss"
                @click.stop="model.clearSummaryEvent()"
              >
                ×
              </button>
            </span>
            <span
              v-if="message.error"
              class="rounded bg-danger px-2 py-0.5 text-[11px] font-semibold text-danger-foreground"
            >
              {{ message.error }}
            </span>
          </header>

          <div
            class="mt-3 space-y-3 break-words text-sm leading-relaxed text-foreground"
          >
            <div
              v-if="model.hasDelegatedActivityForMessage(message.id)"
              class="parallel-activity-redirect"
            >
              Delegated specialist activity is shown in the participant list.
            </div>

            <div
              v-if="model.shouldShowDirectActivity(message)"
              class="direct-activity-wrapper direct-activity-wrapper--sticky"
            >
              <Transition name="activity-pill">
                <button
                  v-if="model.isActivityCollapsed(message.id)"
                  type="button"
                  class="direct-activity-pill"
                  @click="model.expandActivity(message.id)"
                >
                  <span class="direct-activity-pill-dot"></span>
                  <span class="direct-activity-pill-label"
                    >{{ model.agentNameFor(message) }} activity</span
                  >
                  <span class="direct-activity-pill-chevron">›</span>
                </button>
              </Transition>

              <Transition
                @before-enter="model.drawerBeforeEnter"
                @enter="model.drawerEnter"
                @after-enter="model.drawerAfterEnter"
                @before-leave="model.drawerBeforeLeave"
                @leave="model.drawerLeave"
              >
                <div
                  v-if="!model.isActivityCollapsed(message.id)"
                  class="direct-activity"
                >
                  <div class="direct-activity-header">
                    <span class="direct-activity-label"
                      >{{ model.agentNameFor(message) }} activity</span
                    >
                    <button
                      v-if="!message.streaming"
                      type="button"
                      class="direct-activity-collapse-btn"
                      title="Collapse"
                      @click="model.collapseActivity(message.id)"
                    >
                      collapse ›
                    </button>
                    <span v-else class="direct-activity-streaming-dot"></span>
                  </div>
                  <div class="direct-activity-body">
                    <div
                      v-if="model.shouldShowDirectThought(message)"
                      class="direct-activity-thought"
                    >
                      <span class="direct-activity-label">Thought summary</span>
                      <div
                        class="chat-markdown direct-activity-summary"
                        v-html="
                          model.renderMarkdownOrHtml(
                            message.activityThoughtSummary || '',
                            message.streaming,
                          )
                        "
                      ></div>
                    </div>
                  </div>
                </div>
              </Transition>
            </div>

            <div
              v-if="toolCallGroupsForMessage(message).length"
              class="tool-call-groups"
            >
              <template
                v-for="group in toolCallGroupsForMessage(message)"
                :key="group.id"
              >
                <details v-if="group.tools.length > 1" class="tool-call-group">
                  <summary class="tool-call-summary">
                    <span
                      class="tool-call-status-dot"
                      :class="{
                        'tool-call-status-dot--running': group.tools.some(
                          (tool) => tool.status === 'running',
                        ),
                      }"
                      aria-hidden="true"
                    ></span>
                    {{ group.tools.length }} tools used
                  </summary>
                  <div class="tool-call-group-list">
                    <details
                      v-for="tool in group.tools"
                      :key="tool.id"
                      class="tool-call"
                      :class="{
                        'tool-call--running': tool.status === 'running',
                      }"
                    >
                      <summary
                        class="tool-call-summary"
                        :aria-label="`Tool call: ${tool.title}`"
                      >
                        <span
                          class="tool-call-status-dot"
                          aria-hidden="true"
                        ></span>
                        {{ tool.title }}
                      </summary>
                      <div class="tool-call-detail">
                        <span class="tool-call-detail-label">Tool call</span>
                        <pre>{{ tool.args || "No arguments provided." }}</pre>
                        <span class="tool-call-detail-label"
                          >Tool response</span
                        >
                        <pre>{{
                          tool.result ||
                          (tool.status === "running"
                            ? "Running…"
                            : "No response returned.")
                        }}</pre>
                      </div>
                    </details>
                  </div>
                </details>
                <details
                  v-else
                  class="tool-call"
                  :class="{
                    'tool-call--running': group.tools[0].status === 'running',
                  }"
                >
                  <summary
                    class="tool-call-summary"
                    :aria-label="`Tool call: ${group.tools[0].title}`"
                  >
                    <span
                      class="tool-call-status-dot"
                      aria-hidden="true"
                    ></span>
                    {{ group.tools[0].title }}
                  </summary>
                  <div class="tool-call-detail">
                    <span class="tool-call-detail-label">Tool call</span>
                    <pre>{{
                      group.tools[0].args || "No arguments provided."
                    }}</pre>
                    <span class="tool-call-detail-label">Tool response</span>
                    <pre>{{
                      group.tools[0].result ||
                      (group.tools[0].status === "running"
                        ? "Running…"
                        : "No response returned.")
                    }}</pre>
                  </div>
                </details>
              </template>
            </div>

            <div
              v-if="model.hasMemoryContext(message)"
              class="direct-activity-wrapper memory-context-wrapper"
            >
              <Transition name="activity-pill">
                <button
                  v-if="!model.isMemoryContextExpanded(message.id)"
                  type="button"
                  class="direct-activity-pill"
                  :aria-expanded="false"
                  @click="model.expandMemoryContext(message.id)"
                >
                  <span class="direct-activity-pill-dot"></span>
                  <span class="direct-activity-pill-label">
                    Retrieved memories
                    <span
                      v-if="model.memoryContextPillMeta(message)"
                      class="memory-context-pill-meta"
                    >
                      {{ model.memoryContextPillMeta(message) }}
                    </span>
                  </span>
                  <span class="direct-activity-pill-chevron">›</span>
                </button>
              </Transition>

              <Transition
                @before-enter="model.drawerBeforeEnter"
                @enter="model.drawerEnter"
                @after-enter="model.drawerAfterEnter"
                @before-leave="model.drawerBeforeLeave"
                @leave="model.drawerLeave"
              >
                <div
                  v-if="model.isMemoryContextExpanded(message.id)"
                  class="direct-activity memory-context-card"
                >
                  <div class="direct-activity-header">
                    <span class="direct-activity-label"
                      >Retrieved memories</span
                    >
                    <button
                      type="button"
                      class="direct-activity-collapse-btn"
                      :aria-expanded="true"
                      title="Collapse"
                      @click="model.collapseMemoryContext(message.id)"
                    >
                      collapse ›
                    </button>
                  </div>
                  <div class="direct-activity-body memory-context-body">
                    <div
                      v-if="model.memoryContextPillMeta(message)"
                      class="direct-activity-row"
                    >
                      <span class="direct-activity-label">Context</span>
                      <span class="direct-activity-value">
                        {{ model.memoryContextPillMeta(message) }}
                      </span>
                    </div>
                    <div class="direct-activity-thought">
                      <span class="direct-activity-label">Prompt memory</span>
                      <div
                        class="chat-markdown direct-activity-summary"
                        v-html="
                          model.renderMarkdownOrHtml(
                            message.memoryContext?.text || '',
                          )
                        "
                      ></div>
                    </div>
                  </div>
                </div>
              </Transition>
            </div>
            <SkillStatePanel
              v-if="message.skillState?.length"
              :steps="message.skillState"
              class="mb-2"
            />
            <p v-if="message.title" class="font-semibold text-foreground">
              {{ message.title }}
            </p>
            <pre
              v-if="message.toolArgs"
              class="whitespace-pre-wrap rounded-4 border border-border bg-surface-muted/60 p-3 text-xs text-subtle-foreground"
              >{{ message.toolArgs }}</pre
            >
            <!-- Approval prompts are not rendered here. They live in the
                 docked approval bar above the composer so they stay visible
                 wherever the transcript is scrolled. -->
            <div
              v-if="responseTextForMessage(message)"
              :data-response-id="message.role === 'assistant' ? message.id : undefined"
              class="chat-markdown response-text-part"
              :class="{ 'is-streaming': message.streaming }"
              v-html="
                model.renderMarkdownOrHtml(
                  responseTextForMessage(message),
                  message.streaming,
                )
              "
            ></div>
            <div v-if="message.attachments?.length" class="space-y-2">
              <div
                v-if="message.attachments.some((a) => a.kind === 'image')"
                class="flex gap-2 overflow-x-auto pb-1"
              >
                <img
                  v-for="img in message.attachments.filter(
                    (a) => a.kind === 'image',
                  )"
                  :key="img.id"
                  :src="img.previewUrl"
                  :alt="img.name"
                  class="h-16 w-16 cursor-zoom-in rounded border border-border object-cover"
                  @click="model.openImageModal(img)"
                />
              </div>
              <div
                v-if="message.attachments.some((a) => a.kind === 'video')"
                class="space-y-2"
              >
                <video
                  v-for="video in message.attachments.filter(
                    (a) => a.kind === 'video',
                  )"
                  :key="video.id"
                  :src="video.previewUrl"
                  controls
                  preload="metadata"
                  class="max-h-[360px] w-full rounded-4 border border-border bg-black"
                ></video>
              </div>
              <div
                v-if="message.attachments.some((a) => a.kind === 'text')"
                class="flex flex-wrap gap-2"
              >
                <span
                  v-for="t in message.attachments.filter(
                    (a) => a.kind === 'text',
                  )"
                  :key="t.id"
                  class="inline-flex items-center gap-1 rounded-full border border-border bg-surface px-2 py-1 text-[11px]"
                >
                  <span class="max-w-[180px] truncate">{{ t.name }}</span>
                </span>
              </div>
            </div>
            <audio
              v-if="message.audioUrl"
              :src="message.audioUrl"
              controls
              class="w-full"
            ></audio>
            <video
              v-if="message.videoUrl"
              :src="message.videoUrl"
              controls
              preload="metadata"
              class="max-h-[360px] w-full rounded-4 border border-border bg-black"
            ></video>
          </div>
        </article>

        <div
          class="mt-1 flex items-center gap-1 text-xs text-subtle-foreground opacity-0 transition-opacity duration-150 group-hover/msg:opacity-100"
          :class="message.role === 'user' ? 'justify-end pr-1' : ''"
        >
          <button
            v-if="message.role === 'assistant'"
            type="button"
            class="rounded-4 px-2 py-1 transition hover:text-accent"
            :disabled="model.isStreaming || message.streaming"
            title="Regenerate"
            aria-label="Regenerate response"
            @click="model.regenerateAssistant(message)"
          >
            <SolarRefreshIcon class="h-4 w-4" />
          </button>
          <button
            v-if="model.canResumeDurableRun(message)"
            type="button"
            class="rounded-4 px-2 py-1 transition hover:text-accent"
            title="Resume run"
            aria-label="Resume run"
            @click="model.resumeDurableRun(message)"
          >
            Resume
          </button>
          <button
            v-if="message.role === 'assistant' && message.content"
            type="button"
            class="rounded-4 px-2 py-1 transition hover:text-accent"
            :title="model.copiedMessageId === message.id ? 'Copied' : 'Copy'"
            :aria-label="
              model.copiedMessageId === message.id
                ? 'Copied message'
                : 'Copy message'
            "
            @click="model.copyMessage(message)"
          >
            <SolarCopyIcon class="h-4 w-4" />
          </button>
          <button
            v-if="message.role === 'user' && message.content"
            type="button"
            class="rounded-4 px-2 py-1 transition hover:text-accent"
            :title="model.copiedMessageId === message.id ? 'Copied' : 'Copy'"
            :aria-label="
              model.copiedMessageId === message.id
                ? 'Copied message'
                : 'Copy message'
            "
            @click="model.copyMessage(message)"
          >
            <SolarCopyIcon class="h-4 w-4" />
          </button>
          <button
            v-if="
              (message.role === 'assistant' || message.role === 'user') &&
              message.id
            "
            type="button"
            class="rounded-4 px-2 py-1 transition hover:text-accent"
            :disabled="model.isStreaming || message.streaming"
            title="Delete"
            aria-label="Delete message"
            @click="model.deleteChatMessage(message)"
          >
            <SolarTrashIcon class="h-4 w-4" />
          </button>
        </div>
      </div>
    </div>
  </div>

  <button
    type="button"
    class="absolute bottom-20 right-8 z-10 inline-flex h-8 w-8 items-center justify-center rounded-full border border-border/60 bg-surface/95 text-subtle-foreground shadow-1 transition-all duration-150 hover:border-accent/50 hover:text-accent focus-visible:shadow-outline"
    :class="
      model.showScrollToBottom
        ? 'pointer-events-auto translate-y-0 opacity-100'
        : 'pointer-events-none translate-y-1 opacity-0'
    "
    title="Scroll to latest"
    aria-label="Scroll to latest"
    @click="model.handleScrollToLatest"
  >
    <SolarListArrowDownIcon class="h-4 w-4" />
  </button>
</template>

<script setup lang="ts">
import { computed } from "vue";
import ContextInspectorButton from "@/components/chat/ContextInspectorButton.vue";
import SkillStatePanel from "@/components/chat/SkillStatePanel.vue";
import SolarCopyIcon from "@/components/icons/SolarCopy.vue";
import SolarListArrowDownIcon from "@/components/icons/Expand.vue";
import SolarRefreshIcon from "@/components/icons/SolarRefresh.vue";
import SolarTrashIcon from "@/components/icons/SolarTrash.vue";
import type { ChatTranscriptModel } from "@/composables/chat/useChatViewController";
import {
  responsePartsForMessage,
  responseTextForMessage,
  toolCallGroupsForMessage,
} from "@/lib/chat/responseParts";
const props = defineProps<{
  model: ChatTranscriptModel;
}>();

const messagesPaneEl = computed({
  get: () => null,
  set: (value) => props.model.setMessagesPaneRef(value as Element | null),
});
</script>
