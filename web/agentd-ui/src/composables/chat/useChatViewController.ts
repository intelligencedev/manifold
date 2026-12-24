import { computed, nextTick, onMounted, ref, watch } from "vue";
import type { ComponentPublicInstance } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { useRoute, useRouter } from "vue-router";
import { fetchAgentdSettings, listTeams, listAgents } from "@/api/client";
import { fetchChatMessages } from "@/api/chat";
import { renderBlocks, renderMarkdown } from "@/utils/markdown";
import { useChatStore } from "@/stores/chat";
import { useProjectsStore } from "@/stores/projects";
import type { DropdownOption } from "@/types/dropdown";
import {
  chatExportDocument,
  chatMessageRenderSignature,
  parseAgentModelLabel,
  projectDropdownOptions,
} from "@/lib/chat/chatView";
import { useChatInputRequests } from "./chatInputRequests";
import { useChatScroll } from "./chatScroll";
import { useChatVoiceRecording } from "./chatVoiceRecording";
import { useChatTargeting } from "./chatTargeting";
import { useChatActivity } from "./chatActivity";
import { useChatModals } from "./useChatModals";
import { useChatResponseTimers } from "./useChatResponseTimers";
import { useChatSessionPanel } from "./useChatSessionPanel";
import { useChatComposer } from "./useChatComposer";
import { useChatSkillSelection } from "@/composables/chat/useChatSkillSelection";
import { useChatTranscript } from "./useChatTranscript";
import { useContextInspector } from "./useContextInspector";
import { useChatSessionSettings } from "./useChatSessionSettings";
import {
  useBodyScrollLock,
  usePulseSessionRefresh,
  useTimedDismiss,
} from "./useChatPageLifecycle";
import { writeClipboardText } from "@/lib/desktopClipboard";

export function useChatViewController() {
  const isBrowser = typeof window !== "undefined";

  const chat = useChatStore();
  const route = useRoute();
  const router = useRouter();
  const proj = useProjectsStore();
  const summarySettingsQuery = useQuery({
    queryKey: ["agentd-summary-settings"],
    queryFn: fetchAgentdSettings,
    staleTime: 60_000,
    retry: false,
  });

  // --- Core store-derived state ---
  const projects = computed(() => proj.projects);
  const sessions = computed(() => chat.sessions);
  const messagesBySession = computed(() => chat.messagesBySession);
  const sessionsLoading = computed(() => chat.sessionsLoading);
  const agentThreads = computed(() => chat.agentThreads);

  const activeSessionId = computed({
    get: () => chat.activeSessionId,
    set: (v: string) => (chat.activeSessionId = v),
  });
  const draft = ref("");
  const isStreaming = computed(() => chat.isStreaming);
  const composer = ref<HTMLTextAreaElement | null>(null);

  // --- Project override state ---
  const selectedProjectBySession = ref<Record<string, string>>({});
  const pinningSessionIds = ref<Record<string, boolean>>({});

  function hasSelectedProjectOverride(sessionId: string) {
    return Object.prototype.hasOwnProperty.call(
      selectedProjectBySession.value,
      sessionId,
    );
  }

  function projectIdForSession(sessionId: string) {
    return (
      sessions.value.find((s) => s.id === sessionId)?.projectId || ""
    ).trim();
  }

  function setSelectedProjectOverride(
    sessionId: string,
    projectId: string | null,
  ) {
    const next = { ...selectedProjectBySession.value };
    if (projectId === null) delete next[sessionId];
    else next[sessionId] = projectId;
    selectedProjectBySession.value = next;
  }

  const selectedProjectId = computed({
    get: () => {
      const sessionId = activeSessionId.value;
      if (!sessionId) return "";
      if (hasSelectedProjectOverride(sessionId)) {
        return selectedProjectBySession.value[sessionId] || "";
      }
      return projectIdForSession(sessionId);
    },
    set: (v: string) => {
      const sessionId = activeSessionId.value;
      if (!sessionId) return;
      const projectId = (v || "").trim();
      const previousProjectId = selectedProjectId.value;
      if (previousProjectId === projectId) return;
      setSelectedProjectOverride(sessionId, projectId);
      void chat
        .updateSessionProject(sessionId, projectId)
        .then(() => {
          if (selectedProjectBySession.value[sessionId] === projectId) {
            setSelectedProjectOverride(sessionId, null);
          }
        })
        .catch((error) => {
          if (selectedProjectBySession.value[sessionId] === projectId) {
            const storedProjectId = projectIdForSession(sessionId);
            setSelectedProjectOverride(
              sessionId,
              previousProjectId === storedProjectId ? null : previousProjectId,
            );
          }
          console.warn("Failed to persist chat session project:", error);
        });
    },
  });

  const sessionActive = computed(() => Boolean(activeSessionId.value));

  // --- Input requests ---
  const inputRequests = useChatInputRequests({
    activeSessionId,
    chat,
  });

  // --- Render mode ---
  const renderMode = ref<"markdown" | "html">("markdown");
  const imagePrompt = ref(false);

  // --- Agents / Teams queries ---
  const { data: agentsData } = useQuery({
    queryKey: ["agents"],
    queryFn: listAgents,
    staleTime: 5_000,
  });
  const { data: teamsData } = useQuery({
    queryKey: ["teams"],
    queryFn: listTeams,
    staleTime: 5_000,
  });
  const agents = computed(() => agentsData?.value || []);
  const teams = computed(() => teamsData?.value || []);
  const teamsReady = computed(() => Boolean(teamsData?.value));

  // --- Project / render mode dropdown options ---
  const projectOptions = computed<DropdownOption[]>(() =>
    projectDropdownOptions(projects.value, selectedProjectId.value),
  );

  const renderModeOptions = computed<DropdownOption[]>(() => [
    { id: "markdown", label: "markdown", value: "markdown" },
    { id: "html", label: "html", value: "html" },
  ]);

  // --- Active session/messages derived state ---
  const activeSession = computed(() => chat.activeSession);
  const activeMessages = computed(() => chat.activeMessages);
  const chatMessages = computed(() => chat.chatMessages);
  const activeMessagePaging = computed(() => chat.activeMessagePaging);
  const hasOlderMessages = computed(() =>
    Boolean(activeMessagePaging.value?.hasOlder),
  );
  const olderMessagesLoading = computed(() =>
    Boolean(activeMessagePaging.value?.loadingOlder),
  );
  const olderMessagesError = computed(
    () => activeMessagePaging.value?.error || "",
  );
  const activeSummaryEvent = computed(() => chat.activeSummaryEvent);
  const activeThoughtSummaries = computed(() => chat.activeThoughtSummaries);

  // --- Per-conversation toggles ---
  const settings = useChatSessionSettings({
    chat,
    activeSessionId,
    activeSession,
    isStreaming,
  });
  const { memoryEnabled } = settings;

  // Every unanswered request across the conversation, oldest first. Parallel
  // tool calls can block on several at once, so the dock works through them as
  // a queue rather than stacking cards.
  const pendingInputRequests = computed(() =>
    activeMessages.value.flatMap((message) =>
      (message.inputRequests || [])
        .filter((request) => inputRequests.isInputRequestRespondable(request))
        .map((request) => ({ message, request })),
    ),
  );

  const hasPendingInputRequest = computed(
    () => pendingInputRequests.value.length > 0,
  );

  // --- Response timers ---
  const responseTimers = useChatResponseTimers(isBrowser);

  // --- Context inspector ---
  const contextInspector = useContextInspector();

  // --- Scroll ---
  const scroll = useChatScroll({
    activeSessionId,
    hasOlderMessages,
    olderMessagesLoading,
    loadOlderMessages: (sessionId: string) => chat.loadOlderMessages(sessionId),
  });

  // --- Session agent defaults ---
  const sessionAgentDefaults = computed(() =>
    parseAgentModelLabel(activeSession.value?.model || ""),
  );

  // --- Targeting ---
  const targeting = useChatTargeting({
    activeSessionId,
    sessions,
    teams,
    teamsReady,
    agents,
    draft,
    composer,
    autoSizeComposer: () => composerActions.autoSizeComposer(),
    sessionAgentDefaults,
    updateSessionActiveTarget: (sessionId, agent, team) =>
      chat.updateSessionActiveTarget(sessionId, agent, team),
  });

  // --- Composer (needs targeting, so we create it after targeting) ---
  const skillSelection = useChatSkillSelection(selectedProjectId);

  const composerActions = useChatComposer({
    chat,
    activeSessionId,
    draft,
    composer,
    selectedProjectId,
    selectedSkillId: skillSelection.selectedSkillId,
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
    resolveAgentContext: targeting.resolveAgentContext,
    selectedTeam: targeting.selectedTeam,
    selectedAgent: targeting.selectedAgent,
    chatMentionTargets: targeting.chatMentionTargets,
    autoScrollEnabled: scroll.autoScrollEnabled,
  });

  // --- Voice recording (needs draft and autoSizeComposer) ---
  const voiceRecording = useChatVoiceRecording({
    draft,
    autoSizeComposer: composerActions.autoSizeComposer,
  });
  // --- Transcript helpers ---
  const transcriptHelpers = useChatTranscript({
    activeMessages,
    activeSummaryEvent,
    summarySettingsData: summarySettingsQuery.data,
    selectedProjectId,
    activeSessionId,
  });

  // --- Modals ---
  const modalsState = useChatModals({
    activeSessionId,
    scrollMessagesToBottom: scroll.scrollMessagesToBottom,
    autoScrollEnabled: scroll.autoScrollEnabled,
  });

  // --- Session panel ---
  const sessionPanelState = useChatSessionPanel({
    chat,
    activeSessionId,
    sessions,
    sessionsLoading,
    messagesBySession,
    inputRequests,
    scroll,
    pinningSessionIds,
    selectedProjectBySession,
  });

  // --- Activity (cockpit/timeline/participant activity) ---
  const {
    cockpitContextDegrees,
    cockpitContextPercent,
    cockpitContextLabel,
    cockpitContextLegend,
    cockpitContextGradient,
    cockpitContextTitle,
    cockpitTimelineLanes,
    cockpitTimelineTicks,
    runActivitySidebarLabel,
    visibleParticipantActivityItemsForMessage,
    hasDelegatedActivityForMessage,
    isActivityCollapsed,
    expandActivity,
    collapseActivity,
    drawerBeforeEnter,
    drawerEnter,
    drawerAfterEnter,
    drawerBeforeLeave,
    drawerLeave,
    shouldShowDirectActivity,
    shouldShowDirectThought,
    hasMemoryContext,
    isMemoryContextExpanded,
    expandMemoryContext,
    collapseMemoryContext,
    memoryContextPillMeta,
    participantRowClasses,
    participantDotClasses,
    participantStatusLabel,
    participantActivityGroupsFor,
    participantActivityGroupKey,
    participantActivityGroupPrimaryItem,
    toggleParticipantActivityGroup,
    openParticipantActivity,
    selectedParticipantActivityName,
    selectedParticipantActivity,
    selectedParticipantActivityItems,
    closeParticipantActivity,
  } = useChatActivity({
    isBrowser,
    activeSessionId,
    activeMessages,
    agentThreads,
    isStreaming,
    activeThoughtSummaries,
    selectedTeam: targeting.selectedTeam,
    selectedAgent: targeting.selectedAgent,
    selectedTeamConfig: targeting.selectedTeamConfig,
    teamsByName: targeting.teamsByName,
    participantList: targeting.participantList,
    sessionContextMetrics: transcriptHelpers.sessionContextMetrics,
    resolveAgentContext: targeting.resolveAgentContext,
    teamOrchestratorDisplayName: targeting.teamOrchestratorDisplayName,
    responseElapsedMs: responseTimers.responseElapsedMs,
    scrollThreadBodyToBottom: scroll.scrollThreadBodyToBottom,
    scrollActivityPaneToBottom: scroll.scrollActivityPaneToBottom,
    activityAutoScrollEnabled: scroll.activityAutoScrollEnabled,
    activityLastScrollTop: scroll.activityLastScrollTop,
  });

  const showScrollToBottom = computed(
    () => !scroll.autoScrollEnabled.value && chatMessages.value.length > 0,
  );

  // --- Watchers ---
  watch(
    () => activeMessages.value.map(chatMessageRenderSignature),
    () => scroll.scrollMessagesToBottom(),
    { flush: "post" },
  );

  watch(
    () =>
      activeMessages.value.map(
        (m) => `${m.id}:${m.role}:${m.streaming ? 1 : 0}:${m.durationMs ?? ""}`,
      ),
    () => {
      for (const msg of activeMessages.value) {
        if (msg.role !== "assistant") continue;
        if (msg.streaming) responseTimers.ensureResponseTimer(msg);
        else if (
          responseTimers.persistedResponseDurationMs(msg) !== undefined ||
          msg.id in responseTimers.responseElapsedMsByMessageId.value
        ) {
          if (msg.error) responseTimers.pauseResponseTimer(msg.id);
          else responseTimers.finalizeResponseTimer(msg);
        }
      }
    },
    { flush: "post" },
  );

  useTimedDismiss(activeSummaryEvent, () => chat.clearSummaryEvent(), 8000);

  watch(activeSessionId, (sessionId) => {
    contextInspector.close();
    if (sessionId) {
      void chat.loadMessagesFromServer(sessionId);
    }
    responseTimers.stopAllResponseTimers();
  });

  // --- Lifecycle ---
  async function followSession() {
    const requested = route.query.session;
    if (typeof requested !== "string" || !requested) return;
    if (requested === "pulse") await chat.refreshPulseSession();
    if (route.query.session !== requested) return;
    const target = chat.sessions.find((session) =>
      requested === "pulse" ? session.kind === "pulse" : session.id === requested,
    );
    if (target && target.id !== activeSessionId.value) chat.selectSession(target.id);
    if (target && chat.runDiscussion?.id === target.id) {
      composerActions.setDraftValue(chat.runDiscussion.draft);
      chat.runDiscussion = undefined;
    }
    // Consume the link so a later return to this same chat can trigger navigation.
    void router.replace({ query: { ...route.query, session: undefined } });
  }

  watch(() => route.query.session, () => {
    if (route.path === "/chat") void followSession();
  });

  onMounted(() => {
    void proj.refresh({ includeUsage: false });
    void chat.init().then(followSession);
    nextTick(() => {
      composerActions.autoSizeComposer();
      scroll.scrollMessagesToBottom({ force: true, behavior: "auto" });
    });
  });

  // Each composable above disposes its own timers, requests and devices.
  usePulseSessionRefresh(() => chat.refreshPulseSession());
  useBodyScrollLock(isBrowser);

  // --- Remaining actions ---
  async function exportSession(sessionId: string) {
    const session = sessions.value.find((s) => s.id === sessionId);
    if (!session) return;

    const messages = await fetchChatMessages(sessionId);
    const { json, filename } = chatExportDocument(session, messages);
    const blob = new Blob([json], { type: "application/json" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 0);
  }

  function handleMarkdownClick(e: MouseEvent) {
    const target = e.target as HTMLElement;
    const btn = target.closest("[data-copy]") as HTMLElement | null;
    if (!btn) return;
    const wrapper = btn.closest(".md-codeblock") as HTMLElement | null;
    if (!wrapper) return;
    const codeEl = wrapper.querySelector("pre > code") as HTMLElement | null;
    if (!codeEl) return;
    const text = codeEl.innerText || codeEl.textContent || "";
    if (!text) return;
    void writeClipboardText(text)
      .then((copied) => {
        if (!copied) return;
        btn.classList.add("copied");
        btn.textContent = "Copied";
        setTimeout(() => {
          btn.classList.remove("copied");
          btn.textContent = "Copy";
        }, 1200);
      })
      .catch(() => {});
  }

  function renderMarkdownOrHtml(content: string, streaming = false) {
    const projectId = selectedProjectId.value || undefined;
    const projectRoot = projectId
      ? projects.value.find((p) => p.id === projectId)?.rootPath
      : undefined;
    return transcriptHelpers.renderMarkdownOrHtml(
      content,
      renderMode.value,
      (value) => renderMarkdown(value, { streaming, projectId, projectRoot }),
    );
  }

  function renderResponseBlocks(content: string, streaming = false) {
    const projectId = selectedProjectId.value || undefined;
    const projectRoot = projectId
      ? projects.value.find((p) => p.id === projectId)?.rootPath
      : undefined;
    return renderBlocks(content, { streaming, projectId, projectRoot });
  }

  function setSelectedProjectId(value: string) {
    selectedProjectId.value = value;
  }

  function setRenamingName(value: string) {
    sessionPanelState.renamingName.value = value;
  }

  // --- Panel computed returns ---
  const sessionPanel = computed(() => ({
    activeSessionId: activeSessionId.value,
    activeSession: activeSession.value,
    renamingSessionId: sessionPanelState.renamingSessionId.value,
    renamingName: sessionPanelState.renamingName.value,
    sessionsLoading: sessionsLoading.value,
    sessions: sessions.value,
    conversationOptions: sessionPanelState.conversationOptions.value,
    setRenameInput: sessionPanelState.setRenameInput,
    setRenamingName,
    cockpitContextDegrees: cockpitContextDegrees.value,
    cockpitContextPercent: cockpitContextPercent.value,
    cockpitContextLabel: cockpitContextLabel.value,
    cockpitContextLegend: cockpitContextLegend.value,
    cockpitContextGradient: cockpitContextGradient.value,
    cockpitContextTitle: cockpitContextTitle.value,
    sessionPinPending: sessionPanelState.sessionPinPending,
    selectSession: sessionPanelState.selectSession,
    createSession: sessionPanelState.createSession,
    startRename: sessionPanelState.startRename,
    commitRename: sessionPanelState.commitRename,
    cancelRename: sessionPanelState.cancelRename,
    toggleSessionPinned: sessionPanelState.toggleSessionPinned,
    exportSession,
    openDeleteSessionDialog: modalsState.openDeleteSessionDialog,
    checkedSessionIds: sessionPanelState.checkedSessionIds.value,
    sessionDropdownOpen: sessionPanelState.sessionDropdownOpen.value,
    toggleSessionDropdown: sessionPanelState.toggleSessionDropdown,
    closeSessionDropdown: sessionPanelState.closeSessionDropdown,
    toggleSessionChecked: sessionPanelState.toggleSessionChecked,
    isSessionChecked: sessionPanelState.isSessionChecked,
    checkedSessionCount: sessionPanelState.checkedSessionCount.value,
    allSessionsChecked: sessionPanelState.allSessionsChecked.value,
    toggleSelectAll: sessionPanelState.toggleSelectAll,
    openBulkDeleteSessionDialog: modalsState.openBulkDeleteSessionDialog,
    messageCountFor: sessionPanelState.messageCountFor,
    sessionAwaitingInput: sessionPanelState.sessionAwaitingInput,
    sessionIsStreaming: sessionPanelState.sessionIsStreaming,
  }));

  const headerPanel = computed(() => ({
    desktopAllowed: !targeting.selectedTeam.value && agents.value.some(
      (agent) => agent.desktopControl && agent.name.toLowerCase() ===
        (targeting.selectedAgent.value || "orchestrator").toLowerCase(),
    ),
    activeSession: activeSession.value,
    projectSaving: Boolean(
      activeSessionId.value &&
      hasSelectedProjectOverride(activeSessionId.value),
    ),
    projectOptions: projectOptions.value,
    selectedProjectId: selectedProjectId.value,
    setSelectedProjectId,
    memoryEnabled: memoryEnabled.value,
    zeroMemEnabled: settings.zeroMemEnabled.value,
    activeMemorySettingsSaving: settings.activeMemorySettingsSaving.value,
    isStreaming: isStreaming.value,
    setSessionMemorySetting: settings.setSessionMemorySetting,
    setSessionZeroMemSetting: settings.setSessionZeroMemSetting,
    ttsEnabled: settings.ttsEnabled.value,
    ttsNotice: settings.ttsNotice.value,
    ttsStatusTitle: settings.ttsStatusTitle,
    setSessionTtsSetting: settings.setSessionTtsSetting,
  }));

  const timelinePanel = computed(() => ({
    cockpitTimelineLanes: cockpitTimelineLanes.value,
    cockpitTimelineTicks: cockpitTimelineTicks.value,
    runActivitySidebarLabel: runActivitySidebarLabel.value,
  }));

  const transcript = computed(() => ({
    followResponse: scroll.scrollMessagesToBottom,
    rawHtml: renderMode.value === "html",
    hasOlderMessages: hasOlderMessages.value,
    olderMessagesLoading: olderMessagesLoading.value,
    olderMessagesError: olderMessagesError.value,
    chatMessages: chatMessages.value,
    activeSummaryEvent: activeSummaryEvent.value,
    clearSummaryEvent: chat.clearSummaryEvent,
    loadOlderMessages: scroll.preserveMessagesScrollWhileLoadingOlder,
    setMessagesPaneRef: scroll.setMessagesPaneRef,
    handleMessagesScroll: scroll.handleMessagesScroll,
    handleMarkdownClick,
    visibleParticipantActivityItemsForMessage,
    hasDelegatedActivityForMessage,
    isActivityCollapsed,
    expandActivity,
    collapseActivity,
    registerThreadBody: scroll.registerThreadBody,
    handleThreadBodyScroll: scroll.handleThreadBodyScroll,
    drawerBeforeEnter,
    drawerEnter,
    drawerAfterEnter,
    drawerBeforeLeave,
    drawerLeave,
    renderMarkdownOrHtml,
    renderResponseBlocks,
    inspectContext: (messageId: string) => {
      const sessionId = activeSessionId.value;
      if (sessionId && messageId)
        void contextInspector.inspect(sessionId, messageId);
    },
    shouldShowDirectActivity,
    shouldShowDirectThought,
    agentNameFor: (message: any) =>
      transcriptHelpers.agentNameFor(message, message.streaming
        ? { agentName: targeting.resolveAgentContext().agentName, model: message.model }
        : sessionAgentDefaults.value),
    hasMemoryContext,
    isMemoryContextExpanded,
    expandMemoryContext,
    collapseMemoryContext,
    memoryContextPillMeta,
    pendingInputRequests: pendingInputRequests.value,
    submitInputRequest: inputRequests.submitInputRequest,
    inputRequestChoiceSelected: inputRequests.inputRequestChoiceSelected,
    toggleInputRequestChoice: inputRequests.toggleInputRequestChoice,
    isInputRequestSubmitting: inputRequests.isInputRequestSubmitting,
    inputRequestLocalError: inputRequests.inputRequestLocalError,
    inputRequestKey: inputRequests.inputRequestKey,
    inputRequestFieldName: inputRequests.inputRequestFieldName,
    inputRequestDraft: inputRequests.inputRequestDraft,
    setInputRequestDraft: inputRequests.setInputRequestDraft,
    isInputRequestRespondable: inputRequests.isInputRequestRespondable,
    canSubmitInputRequest: inputRequests.canSubmitInputRequest,
    openImageModal: modalsState.openImageModal,
    canResumeDurableRun: composerActions.canResumeDurableRun,
    resumeDurableRun: composerActions.resumeDurableRun,
    stopRun: composerActions.stopStreaming,
    copiedMessageId: composerActions.copiedMessageId.value,
    copyMessage: composerActions.copyMessage,
    regenerateAssistant: composerActions.regenerateAssistant,
    deleteChatMessage: composerActions.deleteChatMessage,
    isStreaming: isStreaming.value,
    labelForRole: transcriptHelpers.labelForRole,
    shouldShowResponseTimer: responseTimers.shouldShowResponseTimer,
    responseElapsedMs: responseTimers.responseElapsedMs,
    formatDuration: responseTimers.formatDuration,
    showScrollToBottom: showScrollToBottom.value,
    handleScrollToLatest: scroll.handleScrollToLatest,
  }));

  const composerPanel = computed(() => ({
    chromeOnly: composerActions.chromeOnly.value,
    chromeError: composerActions.chromeError.value,
    setChromeOnly: composerActions.setChromeOnly,
    startSession: sessionPanelState.createSession,
    creatingSession: sessionPanelState.creatingSession.value,
    creationFailed: sessionPanelState.creationFailed.value,
    sessionActive: sessionActive.value,
    hasPendingInputRequest: hasPendingInputRequest.value,
    mentionMenuOpen: targeting.mentionMenuOpen.value,
    mentionCandidates: targeting.mentionCandidates.value,
    mentionActiveIndex: targeting.mentionActiveIndex.value,
    selectMentionCandidate: targeting.selectMentionCandidate,
    slashMenuOpen: composerActions.slashMenuOpen.value,
    slashCandidates: composerActions.slashCandidates.value,
    slashActiveIndex: composerActions.slashActiveIndex.value,
    selectSlashCandidate: composerActions.selectSlashCandidate,
    updateSlashState: composerActions.updateSlashState,
    slashCommandPending: composerActions.slashCommandPending.value,
    slashCommandError: composerActions.slashCommandError.value,
    slashCommandStatus: composerActions.slashCommandStatus.value,
    draft: draft.value,
    setDraftValue: composerActions.setDraftValue,
    composerPlaceholder: composerActions.composerPlaceholder.value,
    setComposerRef: composerActions.setComposerRef,
    handleComposerKeydown: composerActions.handleComposerKeydown,
    handleComposerInput: composerActions.handleComposerInput,
    handleComposerKeyup: composerActions.handleComposerKeyup,
    updateMentionState: targeting.updateMentionState,
    setFileInputRef: composerActions.setFileInputRef,
    triggerFilePicker: composerActions.triggerFilePicker,
    handleFileInputChange: composerActions.handleFileInputChange,
    handleDrop: composerActions.handleDrop,
    pendingAttachments: composerActions.pendingAttachments.value,
    attachmentError: composerActions.attachmentError.value,
    imageAttachments: composerActions.imageAttachments.value,
    textAttachments: composerActions.textAttachments.value,
    removeAttachment: composerActions.removeAttachment,
    isRecording: voiceRecording.isRecording.value,
    canUseMic: voiceRecording.canUseMic,
    transcriptionError: voiceRecording.lastError.value,
    startRecording: voiceRecording.startRecording,
    stopRecording: voiceRecording.stopRecording,
    imagePrompt: imagePrompt.value,
    setImagePromptValue: composerActions.setImagePromptValue,
    commandPolicyAllowAllActive: settings.commandPolicyAllowAllActive.value,
    commandPolicyDisablePending: settings.commandPolicyDisablePending.value,
    commandPolicyDisableError: settings.commandPolicyDisableError.value,
    openCommandPolicyAllowAllDialog: modalsState.openAllowAllDialog,
    disableSessionCommandPolicyAllowAll:
      settings.disableSessionCommandPolicyAllowAll,
    sendCurrentPrompt: composerActions.sendCurrentPrompt,
    stopStreaming: composerActions.stopStreaming,
    isStreaming: isStreaming.value,
    skillPickerAvailable: skillSelection.available.value,
    skillOptions: skillSelection.stateSkills.value,
    selectedSkillId: skillSelection.selectedSkillId.value,
    selectedSkill: skillSelection.selectedSkill.value,
    skillsLoading: skillSelection.loading.value,
    skillsError: skillSelection.error.value,
    setSelectedSkillId: skillSelection.setSelectedSkillId,
  }));

  const participantsPanel = computed(() => ({
    selectedTeam: targeting.selectedTeam.value,
    setSelectedTeamValue: targeting.setSelectedTeamValue,
    teamOptions: targeting.teamOptions.value,
    participantList: targeting.participantList.value,
    participantRowClasses,
    participantDotClasses,
    participantStatusLabel,
    participantActivityGroupsFor,
    participantActivityGroupKey,
    participantActivityGroupPrimaryItem,
    toggleParticipantActivityGroup,
    openParticipantActivity,
    isActivityCollapsed,
    expandActivity,
    collapseActivity,
    registerThreadBody: scroll.registerThreadBody,
    handleThreadBodyScroll: scroll.handleThreadBodyScroll,
    drawerBeforeEnter,
    drawerEnter,
    drawerAfterEnter,
    drawerBeforeLeave,
    drawerLeave,
    renderMarkdownOrHtml,
    renderResponseBlocks,
  }));

  const modals = computed(() => ({
    showImageModal: modalsState.showImageModal.value,
    modalImage: modalsState.modalImage.value,
    modalImageSrc: modalsState.modalImageSrc.value,
    closeImageModal: modalsState.closeImageModal,
    showDeleteSessionDialog: modalsState.showDeleteSessionDialog.value,
    deleteSessionTarget: modalsState.deleteSessionTarget.value,
    deleteSessionPending: modalsState.deleteSessionPending.value,
    deleteSessionError: modalsState.deleteSessionError.value,
    canConfirmDeleteSession: modalsState.canConfirmDeleteSession.value,
    closeDeleteSessionDialog: modalsState.closeDeleteSessionDialog,
    confirmDeleteSession: () =>
      modalsState.confirmDeleteSession((id) => chat.deleteSession(id)),
    showAllowAllDialog: modalsState.showAllowAllDialog.value,
    allowAllPending: modalsState.allowAllPending.value,
    allowAllError: modalsState.allowAllError.value,
    canConfirmAllowAll: modalsState.canConfirmAllowAll.value,
    closeAllowAllDialog: modalsState.closeAllowAllDialog,
    confirmAllowAll: () =>
      modalsState.confirmAllowAll(async (id) => {
        await chat.updateSessionCommandPolicyAllowAll(id, true);
      }),
    showBulkDeleteSessionDialog: modalsState.showBulkDeleteSessionDialog.value,
    bulkDeleteSessionPending: modalsState.bulkDeleteSessionPending.value,
    bulkDeleteSessionError: modalsState.bulkDeleteSessionError.value,
    bulkDeleteSessionCount: modalsState.bulkDeleteSessionCount.value,
    canConfirmBulkDeleteSession: modalsState.canConfirmBulkDeleteSession.value,
    closeBulkDeleteSessionDialog: modalsState.closeBulkDeleteSessionDialog,
    confirmBulkDeleteSession: async () => {
      const deleted = await modalsState.confirmBulkDeleteSession((id) =>
        chat.deleteSession(id),
      );
      if (deleted) sessionPanelState.clearCheckedSessions();
    },
    selectedParticipantActivityName: selectedParticipantActivityName.value,
    selectedParticipantActivity: selectedParticipantActivity.value,
    selectedParticipantActivityItems: selectedParticipantActivityItems.value,
    setParticipantActivityPaneRef: scroll.setParticipantActivityPaneRef,
    handleActivityPaneScroll: scroll.handleActivityPaneScroll,
    closeParticipantActivity,
    renderMarkdownOrHtml,
    renderResponseBlocks,
  }));

  return {
    sessionPanel,
    headerPanel,
    timelinePanel,
    transcript,
    contextInspector,
    composerPanel,
    participantsPanel,
    modals,
  };
}

export type ChatViewModel = ReturnType<typeof useChatViewController>;
export type ChatSessionPanelModel = ChatViewModel["sessionPanel"]["value"];
export type ChatHeaderPanelModel = ChatViewModel["headerPanel"]["value"];
export type ChatTimelinePanelModel = ChatViewModel["timelinePanel"]["value"];
export type ChatTranscriptModel = ChatViewModel["transcript"]["value"];
export type ChatComposerPanelModel = ChatViewModel["composerPanel"]["value"];
export type ChatParticipantsPanelModel =
  ChatViewModel["participantsPanel"]["value"];
export type ChatModalsModel = ChatViewModel["modals"]["value"];
