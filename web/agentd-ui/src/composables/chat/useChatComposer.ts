import { computed, nextTick, ref, watch } from "vue";
import type { ComponentPublicInstance } from "vue";
import type { Ref } from "vue";
import type { ChatAttachment, ChatMessage } from "@/types/chat";
import { resolveLeadingChatMention } from "@/utils/chatMentions";
import {
  listChatSlashCommands,
  resolveCompletedSlashCommand,
  type ChatSlashCommand,
} from "@/utils/chatSlashCommands";
import { compactChatSession, type ChatCompactResult } from "@/api/chat";
import type { SummaryEvent } from "@/types/chat";
import { writeClipboardText } from "@/lib/desktopClipboard";
import type { useChatResponseTimers } from "./useChatResponseTimers";
import type { useChatTargeting } from "./chatTargeting";
import type { useChatInputRequests } from "./chatInputRequests";
import { selectNativeChatAttachmentFiles } from "@/lib/nativeChatAttachments";
import { confirmDialog } from "@/composables/dialogs";

type ChatStoreActions = {
  sendPrompt: (
    content: string,
    attachments: ChatAttachment[],
    files: Map<string, File>,
    options: Record<string, unknown>,
  ) => Promise<void>;
  updateSessionProject: (
    sessionId: string,
    projectId: string,
  ) => Promise<unknown>;
  stopStreaming: () => void;
  regenerateAssistant: (options: Record<string, unknown>) => Promise<void>;
  resumeDurableRun: (
    sessionId: string,
    messageId: string,
    runId: string,
  ) => Promise<void>;
  deleteMessage: (sessionId: string, messageId: string) => Promise<void>;
  setSummaryEvent: (sessionId: string, event: SummaryEvent | null) => void;
};

type TargetingReturn = ReturnType<typeof useChatTargeting>;
type InputRequestsReturn = ReturnType<typeof useChatInputRequests>;
type ResponseTimersReturn = ReturnType<typeof useChatResponseTimers>;

type AgentContext = { agentName: string; agentModel: string };

export function useChatComposer({
  chat,
  activeSessionId,
  draft,
  composer,
  selectedProjectId,
  selectedSkillId,
  sessionActive,
  hasPendingInputRequest,
  memoryEnabled,
  imagePrompt,
  renderMode,
  isStreaming,
  activeMessages,
  targeting,
  inputRequests,
  responseTimers,
  resolveAgentContext,
  selectedTeam,
  selectedSpecialist,
  chatMentionTargets,
  autoScrollEnabled,
}: {
  chat: ChatStoreActions;
  activeSessionId: Ref<string>;
  draft: Ref<string>;
  composer: Ref<HTMLTextAreaElement | null>;
  selectedProjectId: Ref<string>;
  selectedSkillId: Ref<string>;
  sessionActive: Ref<boolean>;
  hasPendingInputRequest: Ref<boolean>;
  memoryEnabled: Ref<boolean>;
  imagePrompt: Ref<boolean>;
  renderMode: Ref<"markdown" | "html">;
  isStreaming: Ref<boolean>;
  activeMessages: Ref<ChatMessage[]>;
  targeting: TargetingReturn;
  inputRequests: InputRequestsReturn;
  responseTimers: ResponseTimersReturn;
  resolveAgentContext: () => AgentContext;
  selectedTeam: Ref<string>;
  selectedSpecialist: Ref<string>;
  chatMentionTargets: ReturnType<typeof useChatTargeting>["chatMentionTargets"];
  autoScrollEnabled: Ref<boolean>;
}) {
  const chromeOnly = ref(false);
  const chromeError = ref("");
  function setChromeOnly(enabled: boolean) {
    chromeOnly.value = enabled;
    chromeError.value = "";
  }
  watch([activeSessionId, selectedProjectId], () => setChromeOnly(false), {
    flush: "sync",
  });
  const fileInput = ref<HTMLInputElement | null>(null);
  const pendingAttachments = ref<ChatAttachment[]>([]);
  const attachmentError = ref("");
  const filesByAttachment: Map<string, File> = new Map();
  const copiedMessageId = ref<string | null>(null);
  const copiedThoughtSummaries = ref(false);
  const slashQuery = ref("");
  const slashTokenStart = ref<number | null>(null);
  const slashTokenEnd = ref<number | null>(null);
  const slashActiveIndex = ref(0);
  const slashCommandPending = ref(false);
  const slashCommandError = ref("");
  const slashCommandStatus = ref("");

  const slashCandidates = computed(() =>
    listChatSlashCommands(slashQuery.value),
  );
  const slashMenuOpen = computed(() => {
    if (!activeSessionId.value) return false;
    return slashTokenStart.value != null && slashTokenEnd.value != null;
  });

  const imageAttachments = computed(() =>
    pendingAttachments.value.filter((a) => a.kind === "image"),
  );
  const textAttachments = computed(() =>
    pendingAttachments.value.filter((a) => a.kind === "text"),
  );

  const composerPlaceholder = computed(() => {
    if (hasPendingInputRequest.value) {
      return "Answer the request above to continue.";
    }
    if (!sessionActive.value) {
      return "Start a session to send a message.";
    }
    const { agentName } = resolveAgentContext();
    return `Message ${agentName || "orchestrator"}...`;
  });

  function validateFile(f: File): "image" | "text" | null {
    const type = (f.type || "").toLowerCase();
    if (type === "image/png" || type === "image/jpeg") return "image";
    if (type.startsWith("text/")) return "text";
    const name = f.name.toLowerCase();
    if (
      name.endsWith(".png") ||
      name.endsWith(".jpg") ||
      name.endsWith(".jpeg")
    )
      return "image";
    if (name.endsWith(".txt") || name.endsWith(".md") || name.endsWith(".log"))
      return "text";
    return null;
  }

  async function addFiles(files: FileList | File[]) {
    attachmentError.value = "";
    const arr = Array.from(files);
    for (const f of arr) {
      const kind = validateFile(f);
      if (!kind) continue;
      if (kind === "image") {
        const id = crypto.randomUUID();
        filesByAttachment.set(id, f);
        const url = await new Promise<string>((resolve) => {
          const reader = new FileReader();
          reader.onload = () => resolve(String(reader.result));
          reader.readAsDataURL(f);
        });
        pendingAttachments.value.push({
          id,
          kind: "image",
          name: f.name,
          size: f.size,
          mime: f.type || undefined,
          previewUrl: url,
        });
      } else {
        const id = crypto.randomUUID();
        filesByAttachment.set(id, f);
        pendingAttachments.value.push({
          id,
          kind: "text",
          name: f.name,
          size: f.size,
          mime: f.type || undefined,
        });
      }
    }
  }

  function handleFileInputChange(e: Event) {
    const input = e.target as HTMLInputElement;
    if (!input.files) return;
    void addFiles(input.files);
    input.value = "";
  }

  function handleDrop(e: DragEvent) {
    const items = e.dataTransfer?.files;
    if (!items) return;
    void addFiles(items);
  }

  function removeAttachment(id: string) {
    pendingAttachments.value = pendingAttachments.value.filter(
      (a) => a.id !== id,
    );
    filesByAttachment.delete(id);
  }

  function autoSizeComposer() {
    const el = composer.value;
    if (!el) return;
    if (!draft.value || !draft.value.trim()) {
      el.style.height = "";
      return;
    }
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }

  function closeSlashMenu() {
    slashQuery.value = "";
    slashTokenStart.value = null;
    slashTokenEnd.value = null;
    slashActiveIndex.value = 0;
  }

  function updateSlashState() {
    const el = composer.value;
    if (!el) return;
    // Prefer @ mention menu when it is active.
    if (targeting.mentionMenuOpen.value) {
      closeSlashMenu();
      return;
    }

    const value = draft.value || "";
    const cursor =
      typeof el.selectionStart === "number" ? el.selectionStart : value.length;
    const before = value.slice(0, cursor);
    const lastBoundary = Math.max(
      before.lastIndexOf(" "),
      before.lastIndexOf("\n"),
      before.lastIndexOf("\t"),
    );
    const tokenStart = lastBoundary + 1;
    const token = before.slice(tokenStart);
    if (!token.startsWith("/")) {
      closeSlashMenu();
      return;
    }
    // Only trigger when slash starts the token (like Claude Code / Codex).
    const query = before.slice(tokenStart + 1);
    if (/\s/.test(query)) {
      closeSlashMenu();
      return;
    }
    const previousStart = slashTokenStart.value;
    const previousQuery = slashQuery.value;
    slashTokenStart.value = tokenStart;
    slashTokenEnd.value = cursor;
    slashQuery.value = query;
    if (previousStart !== tokenStart || previousQuery !== query) {
      slashActiveIndex.value = 0;
    }
  }

  function selectSlashCandidate(command: ChatSlashCommand) {
    const start = slashTokenStart.value;
    const end = slashTokenEnd.value;
    if (start == null || end == null) return;
    const value = draft.value || "";
    const before = value.slice(0, start);
    const after = value.slice(end);
    const insert = `/${command.name}`;
    draft.value = `${before}${insert}${after}`;
    closeSlashMenu();
    nextTick(() => {
      const el = composer.value;
      if (!el) return;
      el.focus();
      const position = (before + insert).length;
      el.setSelectionRange(position, position);
      autoSizeComposer();
    });
    void executeSlashCommand(command);
  }

  function summaryEventFromCompact(
    result: ChatCompactResult,
  ): SummaryEvent | null {
    if (!result.triggered && !result.nothingToCompact) return null;
    return {
      inputTokens: result.estimatedTokens || 0,
      tokenBudget: result.tokenBudget || 0,
      contextWindow: result.contextWindowTokens,
      reserveTokens: result.reserveBufferTokens,
      messageCount: result.messageCount || 0,
      summarizedCount: result.summarizedCount || 0,
      timestamp: new Date().toISOString(),
    };
  }

  async function executeSlashCommand(command: ChatSlashCommand) {
    if (command.id === "compact") {
      await runCompactCommand();
    }
  }

  async function runCompactCommand() {
    if (slashCommandPending.value) return;
    const sessionId = activeSessionId.value;
    if (!sessionId) {
      slashCommandError.value = "No active conversation.";
      return;
    }
    if (isStreaming.value) {
      slashCommandError.value = "Wait for the current response to finish.";
      return;
    }

    slashCommandPending.value = true;
    slashCommandError.value = "";
    slashCommandStatus.value = "Compacting conversation memory…";
    const previousDraft = draft.value;
    draft.value = "";
    nextTick(() => autoSizeComposer());
    closeSlashMenu();

    try {
      const routingSpecialist =
        (selectedSpecialist.value || "orchestrator").trim() || "orchestrator";
      const teamName = (selectedTeam.value || "").trim();
      const result = await compactChatSession(sessionId, {
        specialist:
          routingSpecialist.toLowerCase() === "orchestrator"
            ? undefined
            : routingSpecialist,
        team: teamName || undefined,
      });
      const summaryEvt = summaryEventFromCompact(result);
      if (summaryEvt) {
        chat.setSummaryEvent(sessionId, summaryEvt);
      }
      if (result.nothingToCompact) {
        slashCommandStatus.value =
          "Nothing new to compact — memory is already up to date.";
      } else if (result.triggered) {
        const modeLabel =
          result.mode === "native+plain"
            ? "native compaction + plain summary"
            : "plain summary";
        slashCommandStatus.value = `Compacted ${result.summarizedCount} messages (${modeLabel}).`;
      } else {
        slashCommandStatus.value = "Compact finished.";
      }
      setTimeout(() => {
        if (slashCommandStatus.value.startsWith("Compact")) {
          slashCommandStatus.value = "";
        }
      }, 8000);
    } catch (error) {
      draft.value = previousDraft;
      nextTick(() => autoSizeComposer());
      const message =
        error instanceof Error ? error.message : "Failed to compact memory.";
      slashCommandError.value = message;
      slashCommandStatus.value = "";
      console.warn("Failed to run /compact:", error);
    } finally {
      slashCommandPending.value = false;
    }
  }

  function handleComposerKeydown(event: KeyboardEvent) {
    if (targeting.mentionMenuOpen.value) {
      if (event.key === "Escape") {
        event.preventDefault();
        targeting.closeMentionMenu();
        return;
      }
      if (event.key === "ArrowDown") {
        event.preventDefault();
        if (targeting.mentionCandidates.value.length) {
          targeting.mentionActiveIndex.value =
            (targeting.mentionActiveIndex.value + 1) %
            targeting.mentionCandidates.value.length;
        }
        return;
      }
      if (event.key === "ArrowUp") {
        event.preventDefault();
        if (targeting.mentionCandidates.value.length) {
          targeting.mentionActiveIndex.value =
            (targeting.mentionActiveIndex.value -
              1 +
              targeting.mentionCandidates.value.length) %
            targeting.mentionCandidates.value.length;
        }
        return;
      }
      if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
        event.preventDefault();
        const cand =
          targeting.mentionCandidates.value[targeting.mentionActiveIndex.value];
        if (cand) targeting.selectMentionCandidate(cand);
        return;
      }
      if (event.key === "Tab") {
        const cand =
          targeting.mentionCandidates.value[targeting.mentionActiveIndex.value];
        if (cand) {
          event.preventDefault();
          targeting.selectMentionCandidate(cand);
        }
        return;
      }
    }

    if (slashMenuOpen.value) {
      if (event.key === "Escape") {
        event.preventDefault();
        closeSlashMenu();
        return;
      }
      if (event.key === "ArrowDown") {
        event.preventDefault();
        if (slashCandidates.value.length) {
          slashActiveIndex.value =
            (slashActiveIndex.value + 1) % slashCandidates.value.length;
        }
        return;
      }
      if (event.key === "ArrowUp") {
        event.preventDefault();
        if (slashCandidates.value.length) {
          slashActiveIndex.value =
            (slashActiveIndex.value - 1 + slashCandidates.value.length) %
            slashCandidates.value.length;
        }
        return;
      }
      if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
        event.preventDefault();
        const cand = slashCandidates.value[slashActiveIndex.value];
        if (cand) selectSlashCandidate(cand);
        return;
      }
      if (event.key === "Tab") {
        const cand = slashCandidates.value[slashActiveIndex.value];
        if (cand) {
          event.preventDefault();
          selectSlashCandidate(cand);
        }
        return;
      }
    }

    if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
      event.preventDefault();
      sendCurrentPrompt();
    }
  }

  function handleComposerInput(nextDraft?: string) {
    if (typeof nextDraft === "string") draft.value = nextDraft;
    autoSizeComposer();
    targeting.updateMentionState();
    updateSlashState();
  }

  function handleComposerKeyup() {
    targeting.updateMentionState();
    updateSlashState();
  }

  async function sendCurrentPrompt() {
    if (hasPendingInputRequest.value) return;
    // Local only. Never fall through to an ordinary model prompt, even when disabled.
    const desktop = /^\/desktop(?:\s+([\s\S]*))?$/i.exec(draft.value.trim());
    if (desktop) {
      const event = new CustomEvent("manifold:desktop-request", {
        cancelable: true,
        detail: { chat: activeSessionId.value, request: desktop[1] || "" },
      });
      if (
        chromeOnly.value ||
        pendingAttachments.value.length ||
        window.dispatchEvent(event)
      ) {
        chromeError.value =
          "Desktop unavailable. Use a local chat without attachments or Chrome-only mode.";
      } else {
        chromeError.value = "";
        draft.value = "";
      }
      return;
    }
    const command = resolveCompletedSlashCommand(draft.value);
    if (command) {
      await executeSlashCommand(command);
      return;
    }
    await sendPrompt(draft.value);
  }

  async function sendPrompt(
    text: string,
    options: { echoUser?: boolean } = {},
  ) {
    const content = text.trim();
    if (!sessionActive.value) return;
    if (!content && !pendingAttachments.value.length) return;

    const restrict = chromeOnly.value;
    const mentioned = resolveLeadingChatMention(
      content,
      chatMentionTargets.value,
    );
    chromeError.value = "";
    if (
      restrict &&
      (selectedTeam.value ||
        mentioned.kind === "team" ||
        selectedSkillId.value ||
        imagePrompt.value ||
        pendingAttachments.value.length)
    ) {
      chromeError.value =
        "Chrome-only research requires a text message without a team, skill or attachment.";
      return;
    }
    setChromeOnly(false);
    responseTimers.stopAllResponseTimers();

    const previousDraft = draft.value;
    try {
      const sessionId = activeSessionId.value;
      const projectId = selectedProjectId.value.trim();
      if (sessionId && projectId) {
        void chat.updateSessionProject(sessionId, projectId).catch((error) => {
          console.warn("Failed to persist chat session project:", error);
        });
      }

      autoScrollEnabled.value = true;
      draft.value = options.echoUser === false ? draft.value : "";
      nextTick(() => autoSizeComposer());
      const attachmentsToSend = [...pendingAttachments.value];
      const filesByAttachmentSnapshot = new Map(filesByAttachment);
      if (attachmentsToSend.some((att) => att.kind === "image")) {
        pendingAttachments.value = pendingAttachments.value.filter(
          (att) => att.kind !== "image",
        );
      }
      let teamName = (selectedTeam.value || "").trim() || undefined;
      let routingSpecialist =
        (selectedSpecialist.value || "orchestrator").trim() || "orchestrator";
      let routingTargetName = routingSpecialist;
      if (mentioned.kind === "team" && mentioned.name) {
        teamName = mentioned.name;
        selectedTeam.value = teamName;
        selectedSpecialist.value = "orchestrator";
        routingSpecialist = "orchestrator";
        routingTargetName = teamName;
      } else if (mentioned.kind === "specialist" && mentioned.name) {
        routingSpecialist = mentioned.name;
        selectedSpecialist.value = routingSpecialist;
        routingTargetName = routingSpecialist;
      } else if (
        teamName &&
        routingSpecialist.toLowerCase() === "orchestrator"
      ) {
        routingTargetName = teamName;
      }
      const specialist =
        routingSpecialist.toLowerCase() !== "orchestrator"
          ? routingSpecialist
          : undefined;
      const { agentName, agentModel } = resolveAgentContext();
      await chat.sendPrompt(
        content,
        attachmentsToSend,
        filesByAttachmentSnapshot,
        {
          ...options,
          chromeOnly: restrict || undefined,
          specialist,
          routingSpecialist,
          routingTargetName,
          teamName,
          projectId: projectId || undefined,
          skillId: selectedSkillId.value || undefined,
          memoryEnabled: memoryEnabled.value,
          image: imagePrompt.value,
          imageSize: "1K",
          agentName,
          agentModel,
        },
      );
    } catch (error) {
      if (options.echoUser !== false) {
        draft.value = previousDraft;
        nextTick(() => autoSizeComposer());
      }
      console.warn("Failed to send chat prompt:", error);
    } finally {
      pendingAttachments.value = [];
      filesByAttachment.clear();
    }
  }

  function stopStreaming() {
    chat.stopStreaming();
  }

  function canResumeDurableRun(message: ChatMessage) {
    return Boolean(
      message.role === "assistant" &&
      message.error &&
      message.runId &&
      !message.streaming &&
      !isStreaming.value,
    );
  }

  async function regenerateAssistant(message: ChatMessage) {
    if (!sessionActive.value || message.role !== "assistant" || !message.id)
      return;
    const routingSpecialist =
      (selectedSpecialist.value || "orchestrator").trim() || "orchestrator";
    const specialist =
      routingSpecialist && routingSpecialist.toLowerCase() !== "orchestrator"
        ? routingSpecialist
        : undefined;
    const teamName = selectedTeam.value || undefined;
    const routingTargetName =
      teamName && !specialist ? teamName : routingSpecialist;
    const { agentName, agentModel } = resolveAgentContext();
    const sessionId = activeSessionId.value;
    const projectId = selectedProjectId.value.trim();
    if (sessionId && projectId) {
      await chat.updateSessionProject(sessionId, projectId);
    }
    await chat.regenerateAssistant({
      specialist,
      routingSpecialist,
      routingTargetName,
      teamName,
      projectId,
      memoryEnabled: memoryEnabled.value,
      agentName,
      agentModel,
      messageId: message.id,
    });
  }

  async function resumeDurableRun(message: ChatMessage) {
    const runId = message.runId?.trim();
    const sessionId = activeSessionId.value;
    if (!runId || !sessionId || message.role !== "assistant") return;
    await chat.resumeDurableRun(sessionId, message.id, runId);
  }

  function copyMessage(message: ChatMessage) {
    if (!message.content) return;
    void writeClipboardText(message.content)
      .then((copied) => {
        if (!copied) return;
        copiedMessageId.value = message.id;
        setTimeout(() => {
          if (copiedMessageId.value === message.id) {
            copiedMessageId.value = null;
          }
        }, 1500);
      })
      .catch(() => {
        copiedMessageId.value = null;
      });
  }

  async function deleteChatMessage(message: ChatMessage) {
    const sessionId = activeSessionId.value;
    if (!sessionId || !message?.id) return;
    if (isStreaming.value || message.streaming) return;
    const label = message.role === "user" ? "user" : "assistant";
    const ok = await confirmDialog(`Delete this ${label} message?`, {
      title: "Delete message",
      confirmLabel: "Delete",
      destructive: true,
    });
    if (!ok) return;
    try {
      await chat.deleteMessage(sessionId, message.id);
    } catch (error) {
      console.warn("Failed to delete message", error);
    }
  }

  function copyThoughtSummaries(
    selectedActivityThoughtSummaries: Ref<string[]>,
  ) {
    const summaries = selectedActivityThoughtSummaries.value || [];
    if (!summaries.length) return;

    const text = summaries
      .map((summary) => {
        const raw = (summary || "").trim();
        if (!raw) return "";
        if (renderMode.value !== "html") return raw;

        try {
          const doc = new DOMParser().parseFromString(raw, "text/html");
          return (doc.body?.textContent || "").trim();
        } catch {
          return raw;
        }
      })
      .filter(Boolean)
      .join("\n\n")
      .trim();

    if (!text) return;

    const setCopied = () => {
      copiedThoughtSummaries.value = true;
      setTimeout(() => {
        copiedThoughtSummaries.value = false;
      }, 1200);
    };

    void writeClipboardText(text)
      .then((copied) => {
        if (copied) setCopied();
      })
      .catch(() => {
        copiedThoughtSummaries.value = false;
      });
  }

  function setDraftValue(value: string) {
    draft.value = value;
  }

  function setImagePromptValue(value: boolean) {
    imagePrompt.value = value;
  }

  function setComposerRef(el: Element | ComponentPublicInstance | null) {
    composer.value = el as HTMLTextAreaElement | null;
  }

  function setFileInputRef(el: Element | ComponentPublicInstance | null) {
    fileInput.value = el as HTMLInputElement | null;
  }

  async function triggerFilePicker() {
    attachmentError.value = "";
    try {
      const files = await selectNativeChatAttachmentFiles();
      if (files === null) {
        fileInput.value?.click();
        return;
      }
      await addFiles(files);
    } catch (error) {
      attachmentError.value =
        error instanceof Error
          ? error.message
          : "Failed to select chat attachments.";
    }
  }

  return {
    chromeOnly,
    chromeError,
    setChromeOnly,
    fileInput,
    pendingAttachments,
    attachmentError,
    imageAttachments,
    textAttachments,
    copiedMessageId,
    copiedThoughtSummaries,
    composerPlaceholder,
    autoSizeComposer,
    validateFile,
    addFiles,
    handleFileInputChange,
    handleDrop,
    removeAttachment,
    handleComposerKeydown,
    handleComposerInput,
    handleComposerKeyup,
    slashMenuOpen,
    slashCandidates,
    slashActiveIndex,
    selectSlashCandidate,
    updateSlashState,
    closeSlashMenu,
    slashCommandPending,
    slashCommandError,
    slashCommandStatus,
    sendCurrentPrompt,
    sendPrompt,
    stopStreaming,
    canResumeDurableRun,
    regenerateAssistant,
    resumeDurableRun,
    copyMessage,
    deleteChatMessage,
    copyThoughtSummaries,
    setDraftValue,
    setImagePromptValue,
    setComposerRef,
    setFileInputRef,
    triggerFilePicker,
  };
}
