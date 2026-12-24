<template>
  <div
    ref="messagesPaneEl"
    class="chat-message-scroll flex flex-1 flex-col min-h-0 overflow-y-auto overflow-x-hidden overscroll-contain"
    @scroll="model.handleMessagesScroll"
    @click="model.handleMarkdownClick"
  >
    <div
      class="chat-content-column flex min-h-full flex-1 flex-col space-y-3 px-4 py-5 pb-2 xl:px-5"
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
          {{ readOnly ? "No archived Pulse messages." : "Hello there. Ready to dive in?" }}
        </p>
      </div>

      <div
        v-for="message in model.chatMessages"
        :key="message.id"
        class="group/msg relative w-full"
      >
        <p v-if="message.role === 'system' && message.id?.startsWith('context-reset-')"
           class="border-t border-border pt-2 text-center text-xs text-muted-foreground">Context cleared</p>
        <article v-else
          :class="[
            'relative min-w-0',
            message.role === 'user'
              ? 'user-message-card ml-auto w-fit max-w-[92%] sm:max-w-[80%] rounded-2xl rounded-br-md border px-3.5 py-2.5'
              : 'assistant-message-card space-y-2 py-1 pr-6',
          ]"
        >
          <header class="flex flex-wrap items-center gap-2">
            <template v-if="message.role === 'assistant'">
              <span class="text-sm font-semibold text-foreground">
                {{ model.agentNameFor(message) }}
              </span>
              <ContextInspectorButton
                :disabled="model.isStreaming || message.streaming"
                @click="model.inspectContext(message.id)"
              />
            </template>
            <span v-else class="sr-only">
              {{ model.labelForRole(message.role) }}
            </span>
            <span
              v-if="model.shouldShowResponseTimer(message)"
              class="text-xs tabular-nums text-subtle-foreground"
              :title="
                message.streaming ? 'Response time (running)' : 'Response time'
              "
            >
              {{ model.formatDuration(model.responseElapsedMs(message)) }}
            </span>
            <span
              v-if="message.streaming"
              class="flex items-center gap-1 text-xs text-live"
            >
              <span
                class="h-1.5 w-1.5 rounded-full bg-live"
                :class="{ 'halo-pulse': !runIsSuspended(message) }"
              ></span>
              <span
                data-testid="run-state"
                :title="runStateDetail(message) || undefined"
              >
                {{ runStateLabel(message) }}
              </span>
            </span>
            <span
              v-if="runStalledForMs(message, nowMs) > 0"
              data-testid="run-stalled"
              class="flex items-center gap-1 text-xs font-medium text-warning"
              title="Time since the run last produced output or finished a tool"
            >
              No progress for {{ formatIdle(runStalledForMs(message, nowMs)) }}
              <button
                type="button"
                class="rounded-4 px-1.5 py-0.5 underline transition hover:text-accent"
                @click="model.stopRun()"
              >
                Stop
              </button>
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
              v-if="message.error && !message.runFailure"
              class="rounded bg-danger px-2 py-0.5 text-[11px] font-semibold text-danger-foreground"
            >
              {{ message.error }}
            </span>
          </header>

          <section
            v-if="message.runFailure && message.error"
            data-testid="run-recovery"
            role="status"
            class="space-y-2 rounded-4 border border-warning/50 bg-warning/10 px-3 py-2 text-sm text-foreground"
          >
            <p class="font-semibold">
              {{
                message.runFailure.code === "recovery_exhausted"
                  ? "Recovery exhausted"
                  : "Output limit reached"
              }}
            </p>
            <p class="text-[13px] leading-snug">
              {{ runFailureText(message.error) }}
            </p>
            <div class="flex flex-wrap items-center gap-2 text-xs">
              <button
                v-if="model.canResumeDurableRun(message)"
                type="button"
                class="rounded-4 border border-border px-2 py-1 font-medium transition hover:text-accent"
                @click="model.resumeDurableRun(message)"
              >
                Resume
              </button>
              <RouterLink
                v-if="suggestsOtherModel(message)"
                :to="{ name: 'settings' }"
                class="rounded-4 border border-border px-2 py-1 font-medium transition hover:text-accent"
              >
                Change model or reasoning effort
              </RouterLink>
            </div>
          </section>

          <div
            class="space-y-3 break-words text-[15px] leading-relaxed text-foreground"
          >
            <button
              v-if="model.hasDelegatedActivityForMessage(message.id)"
              type="button"
              class="text-xs font-medium text-accent focus-visible:shadow-outline"
              @click="$emit('inspect')"
            >
              View agent activity ›
            </button>
            <details
              v-if="model.shouldShowDirectActivity(message)"
              class="direct-activity-wrapper direct-activity-wrapper--sticky"
              @toggle="onThoughtToggle"
            >
              <summary
                class="cursor-pointer text-xs font-medium text-subtle-foreground focus-visible:shadow-outline"
              >
                {{ model.agentNameFor(message) }} activity
              </summary>
              <div
                v-if="model.shouldShowDirectThought(message)"
                class="direct-activity mt-2"
              >
                <span class="direct-activity-label">Thought summary</span>
                <div
                  v-auto-scroll-bottom="message.activityThoughtSummary || ''"
                  class="chat-markdown direct-activity-summary direct-activity-summary--thought"
                  v-html="
                    model.renderMarkdownOrHtml(
                      message.activityThoughtSummary || '',
                      message.streaming,
                    )
                  "
                ></div>
              </div>
            </details>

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
                    <span
                      v-if="message.streaming"
                      class="truncate text-foreground"
                      >{{ group.tools.at(-1)?.title }}</span
                    >
                  </summary>
                  <div class="tool-call-group-list">
                    <p
                      v-if="group.tools.length > MAX_VISIBLE_TOOL_CALLS"
                      class="px-2 py-1 text-[11px] text-subtle-foreground"
                    >
                      Showing latest {{ MAX_VISIBLE_TOOL_CALLS }} of
                      {{ group.tools.length }} calls (full history in logs)
                    </p>
                    <details
                      v-for="tool in visibleToolCalls(group.tools)"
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
            <ChatResponseText
              v-if="message.role === 'assistant'"
              :data-response-id="message.id"
              :text="responseTextForMessage(message)"
              :streaming="!!message.streaming"
              :immediate="
                !!(
                  message.error ||
                  message.stopped ||
                  message.interrupted ||
                  model.rawHtml
                )
              "
              :render="model.renderMarkdownOrHtml"
              :render-blocks="model.renderResponseBlocks"
              :raw-html="model.rawHtml"
              @open-image="
                (src, alt) =>
                  model.openImageModal({
                    id: src,
                    name: alt || 'Image',
                    kind: 'image',
                    size: 0,
                    previewUrl: src,
                  })
              "
              @progress="model.followResponse"
            />
            <div
              v-else-if="responseTextForMessage(message)"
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
          v-if="!readOnly"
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
    class="absolute bottom-40 right-8 z-10 inline-flex h-8 w-8 items-center justify-center rounded-full border border-border/60 bg-surface/95 text-subtle-foreground shadow-1 transition-all duration-150 hover:border-accent/50 hover:text-accent focus-visible:shadow-outline"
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
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { RouterLink } from "vue-router";
import {
  formatIdle,
  runStalledForMs,
  runStateDetail,
  runStateLabel,
  suggestsOtherModel,
} from "@/lib/chat/runStatus";
import type { ChatMessage } from "@/types/chat";
import ChatResponseText from "./ChatResponseText.vue";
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
defineEmits<{ inspect: [] }>();
const props = defineProps<{
  model: ChatTranscriptModel;
  readOnly?: boolean;
}>();

// A coarse clock for stall text; the response timer keeps its own.
const nowMs = ref(Date.now());
let stallClock: ReturnType<typeof setInterval> | undefined;
onMounted(() => {
  stallClock = setInterval(() => {
    nowMs.value = Date.now();
  }, 1000);
});
onBeforeUnmount(() => {
  if (stallClock) clearInterval(stallClock);
});

function runIsSuspended(message: ChatMessage) {
  const phase = message.runStatus?.phase;
  return phase === "paused_sleep" || phase === "reclaimed";
}

/** The server prefixes stored failures; the panel has its own heading. */
function runFailureText(text: string) {
  return text.replace(/^\(error\)\s*/, "");
}

// Cap visible tool calls in chat while preserving full history in store/logs.
const MAX_VISIBLE_TOOL_CALLS = 5;
function visibleToolCalls<T>(tools: T[]): T[] {
  return tools.length > MAX_VISIBLE_TOOL_CALLS
    ? tools.slice(-MAX_VISIBLE_TOOL_CALLS)
    : tools;
}

// Auto-scroll thought summary to bottom on new content unless user scrolled up.
const autoScrollSticky = new WeakMap<HTMLElement, boolean>();
const autoScrollHandlers = new WeakMap<HTMLElement, () => void>();
const vAutoScrollBottom = {
  mounted(el: HTMLElement) {
    autoScrollSticky.set(el, true);
    const onScroll = () => {
      const distance = el.scrollHeight - el.scrollTop - el.clientHeight;
      autoScrollSticky.set(el, distance <= 24);
    };
    autoScrollHandlers.set(el, onScroll);
    el.addEventListener("scroll", onScroll, { passive: true });
    el.scrollTop = el.scrollHeight;
  },
  updated(el: HTMLElement) {
    if (autoScrollSticky.get(el) !== false) {
      el.scrollTop = el.scrollHeight;
    }
  },
  beforeUnmount(el: HTMLElement) {
    const onScroll = autoScrollHandlers.get(el);
    if (onScroll) el.removeEventListener("scroll", onScroll);
    autoScrollHandlers.delete(el);
    autoScrollSticky.delete(el);
  },
};

function onThoughtToggle(event: Event) {
  const details = event.currentTarget as HTMLDetailsElement | null;
  if (!details?.open) return;
  const el = details.querySelector<HTMLElement>(".direct-activity-summary--thought");
  if (el && autoScrollSticky.get(el) !== false) {
    el.scrollTop = el.scrollHeight;
  }
}

const messagesPaneEl = computed({
  get: () => null,
  set: (value) => props.model.setMessagesPaneRef(value as Element | null),
});
</script>
