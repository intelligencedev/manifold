import {
  computed,
  getCurrentScope,
  nextTick,
  onScopeDispose,
  ref,
  watch,
} from "vue";
import type { ComputedRef, Ref } from "vue";
import type { SpecialistTeam } from "@/api/client";
import type {
  AgentThread,
  ChatContextMetrics,
  ChatMessage,
} from "@/types/chat";
import {
  activityItemFromThread,
  activityStateLabel,
  cockpitTimeline,
  contextGradient,
  contextLabel,
  contextLegend,
  contextPercent,
  contextTitle,
  findLast,
  memoryContextPillMeta,
  orchestratorActivityItem as buildOrchestratorItem,
  safeTimestampMs,
  sortActivityItems,
  timelineItems,
  type ActivityStatus,
  type SpecialistActivityItem,
} from "@/lib/chat/activity";
import type { Participant } from "./chatTargeting";

export type {
  ActivityStatus,
  CockpitContextSegment,
  CockpitContextSegmentKind,
  CockpitTimelineLane,
  CockpitTimelineSegment,
  CockpitTimelineTick,
  SpecialistActivityItem,
} from "@/lib/chat/activity";

export type ParticipantActivityGroup = {
  participant: Participant;
  item: SpecialistActivityItem;
  children: ParticipantActivityGroup[];
  running: boolean;
  collapsed: boolean;
};

export type ParticipantToolCall = {
  id: string;
  title: string;
  args: string;
  output: string;
  createdAt: string;
  createdAtMs: number;
  agentName: string;
  status: ActivityStatus;
};

type AgentContext = { agentName: string; agentModel: string };
type TeamConfig = SpecialistTeam;

const COCKPIT_TIMELINE_LIVE_UPDATE_MS = 100;

export function useChatActivity(params: {
  isBrowser: boolean;
  activeSessionId: Ref<string>;
  activeMessages: ComputedRef<ChatMessage[]>;
  agentThreads: ComputedRef<AgentThread[]>;
  isStreaming: ComputedRef<boolean>;
  activeThoughtSummaries: ComputedRef<string[]>;
  selectedTeam: Ref<string>;
  selectedSpecialist: Ref<string>;
  selectedTeamConfig: ComputedRef<TeamConfig | null | undefined>;
  teamsByName: ComputedRef<Map<string, TeamConfig>>;
  participantList: ComputedRef<Participant[]>;
  sessionContextMetrics: ComputedRef<ChatContextMetrics | undefined>;
  resolveAgentContext: () => AgentContext;
  teamOrchestratorDisplayName: (team: TeamConfig) => string;
  responseElapsedMs: (message: ChatMessage) => number;
  scrollThreadBodyToBottom: (id: string) => void;
  scrollActivityPaneToBottom: (options?: {
    force?: boolean;
    behavior?: ScrollBehavior;
  }) => void;
  activityAutoScrollEnabled: Ref<boolean>;
  activityLastScrollTop: Ref<number>;
}) {
  const {
    isBrowser,
    activeSessionId,
    activeMessages,
    agentThreads,
    isStreaming,
    activeThoughtSummaries,
    selectedTeam,
    selectedSpecialist,
    selectedTeamConfig,
    teamsByName,
    participantList,
    sessionContextMetrics,
    resolveAgentContext,
    teamOrchestratorDisplayName,
    responseElapsedMs,
    scrollThreadBodyToBottom,
    scrollActivityPaneToBottom,
    activityAutoScrollEnabled,
    activityLastScrollTop,
  } = params;

  const selectedActivityId = ref<string | null>(null);
  const selectedParticipantActivityName = ref<string | null>(null);
  const cockpitTimelineNowMs = ref(Date.now());
  let cockpitTimelineLiveInterval: number | null = null;

  const lastAssistant = computed(() =>
    findLast(activeMessages.value, (msg) => msg.role === "assistant"),
  );
  const lastAssistantId = computed(() => lastAssistant.value?.id || "");

  function orchestratorActivityItem(): SpecialistActivityItem {
    const { agentName, agentModel } = resolveAgentContext();
    const assistant = lastAssistant.value;
    return buildOrchestratorItem({
      agentName,
      agentModel,
      teamName: selectedTeamConfig.value?.name?.trim() || undefined,
      assistant,
      streaming: isStreaming.value,
      thoughtSummaries: activeThoughtSummaries.value,
      elapsedMs: assistant ? responseElapsedMs(assistant) : 0,
      now: cockpitTimelineNowMs.value,
    });
  }

  function runActivityItemsForMessage(messageId: string) {
    if (!messageId) return [];
    const items = agentThreads.value
      .filter((thread) => thread.assistantMessageId === messageId)
      .map(activityItemFromThread);
    const isLastAssistantMessage = messageId === lastAssistantId.value;
    const shouldShowOrchestrator =
      isLastAssistantMessage &&
      (activeThoughtSummaries.value.length > 0 ||
        (lastAssistant.value?.activityToolEntries?.length ?? 0) > 0 ||
        (isStreaming.value && items.length === 0) ||
        (Boolean(selectedTeamConfig.value) && Boolean(lastAssistant.value)));
    if (shouldShowOrchestrator) items.unshift(orchestratorActivityItem());

    return sortActivityItems(items);
  }

  const runActivityItems = computed<SpecialistActivityItem[]>(() =>
    runActivityItemsForMessage(lastAssistantId.value),
  );

  const visibleParticipantActivityItems = computed(() =>
    runActivityItems.value.filter((item) => !item.isOrchestrator),
  );

  function visibleParticipantActivityItemsForMessage(messageId: string) {
    return runActivityItemsForMessage(messageId).filter(
      (item) => !item.isOrchestrator,
    );
  }

  const runActivityCounts = computed(() => {
    const counts = { running: 0, done: 0, stopped: 0, error: 0, idle: 0 };
    for (const item of runActivityItems.value) counts[item.status] += 1;
    return counts;
  });

  const runActivityState = computed<ActivityStatus>(() => {
    if (runActivityCounts.value.error > 0) return "error";
    if (runActivityCounts.value.running > 0 || isStreaming.value)
      return "running";
    if (runActivityCounts.value.stopped > 0) return "stopped";
    if (runActivityCounts.value.done > 0) return "done";
    return "idle";
  });

  const runActivityStateLabel = computed(() =>
    activityStateLabel(runActivityState.value),
  );

  const runActivitySidebarLabel = computed(() => {
    const count = runActivityItems.value.length;
    if (!count) return "Idle";
    return `${count} thread${count === 1 ? "" : "s"}`;
  });

  const selectedActivityItem = computed(() => {
    const selected = selectedActivityId.value;
    return (
      visibleParticipantActivityItems.value.find(
        (item) => item.id === selected,
      ) ||
      visibleParticipantActivityItems.value[0] ||
      null
    );
  });

  const selectedActivityThoughtSummaries = computed(
    () => selectedActivityItem.value?.thoughtSummaries || [],
  );

  function shouldShowDirectActivity(message: ChatMessage) {
    return message.role === "assistant" && shouldShowDirectThought(message);
  }

  function shouldShowDirectThought(message: ChatMessage) {
    return Boolean(message.activityThoughtSummary);
  }

  function hasMemoryContext(message: ChatMessage) {
    return Boolean(message.memoryContext?.text?.trim());
  }

  // --- Collapsible activity panel per message ---
  const collapsedActivityIds = ref<Set<string>>(new Set());
  const manuallyExpandedParticipantActivityKeys = ref<Set<string>>(new Set());

  function setCollapsedActivityIds(ids: Set<string>) {
    collapsedActivityIds.value = ids;
  }

  function isActivityCollapsed(id: string): boolean {
    return collapsedActivityIds.value.has(id);
  }

  function collapseActivity(id: string) {
    setCollapsedActivityIds(new Set([...collapsedActivityIds.value, id]));
  }

  function expandActivity(id: string) {
    const next = new Set(collapsedActivityIds.value);
    next.delete(id);
    setCollapsedActivityIds(next);
  }

  const expandedMemoryContextIds = ref<Set<string>>(new Set());

  function isMemoryContextExpanded(id: string): boolean {
    return expandedMemoryContextIds.value.has(id);
  }

  function collapseMemoryContext(id: string) {
    const next = new Set(expandedMemoryContextIds.value);
    next.delete(id);
    expandedMemoryContextIds.value = next;
  }

  function expandMemoryContext(id: string) {
    expandedMemoryContextIds.value = new Set([
      ...expandedMemoryContextIds.value,
      id,
    ]);
  }

  // Drawer JS transition hooks
  function drawerBeforeEnter(el: Element) {
    const e = el as HTMLElement;
    e.style.height = "0";
    e.style.overflow = "hidden";
  }
  function drawerEnter(el: Element, done: () => void) {
    const e = el as HTMLElement;
    const h = e.scrollHeight;
    e.style.transition = "height 0.28s cubic-bezier(0.4, 0, 0.2, 1)";
    e.style.height = h + "px";
    e.addEventListener("transitionend", done, { once: true });
  }
  function drawerAfterEnter(el: Element) {
    const e = el as HTMLElement;
    e.style.height = "auto";
    e.style.overflow = "";
    e.style.transition = "";
  }
  function drawerBeforeLeave(el: Element) {
    const e = el as HTMLElement;
    e.style.height = e.scrollHeight + "px";
    e.style.overflow = "hidden";
  }
  function drawerLeave(el: Element, done: () => void) {
    const e = el as HTMLElement;
    requestAnimationFrame(() => {
      e.style.transition = "height 0.22s cubic-bezier(0.4, 0, 0.2, 1)";
      e.style.height = "0";
      e.addEventListener("transitionend", done, { once: true });
    });
  }

  // Auto-collapse activity panel when streaming finishes
  watch(
    () => activeMessages.value.map((m) => `${m.id}:${m.streaming ? 1 : 0}`),
    (cur, prev) => {
      if (!prev) return;
      for (let i = 0; i < cur.length; i++) {
        const [id, streaming] = (cur[i] || "").split(":");
        const [, prevStreaming] = (prev[i] || "").split(":");
        // Transitioned from streaming → done
        if (prevStreaming === "1" && streaming === "0" && id) {
          const msg = activeMessages.value.find((m) => m.id === id);
          if (msg && shouldShowDirectActivity(msg)) {
            collapseActivity(id);
          }
        }
      }
    },
    { flush: "post" },
  );

  // Auto-scroll parallel activity card bodies on content changes
  watch(
    () =>
      visibleParticipantActivityItems.value.map(
        (i) =>
          `${i.id}:${i.description}:${i.thoughtSummaries.length}:${i.response.length}`,
      ),
    () => {
      for (const item of visibleParticipantActivityItems.value) {
        scrollThreadBodyToBottom(item.id);
      }
    },
    { flush: "post" },
  );

  // Active participant activity expands while running, then collapses when complete.
  watch(
    () =>
      visibleParticipantActivityItems.value.map(
        (item) => `${item.id}:${item.status}`,
      ),
    () => {
      const nextCollapsed = new Set(collapsedActivityIds.value);
      const nextManual = new Set(manuallyExpandedParticipantActivityKeys.value);
      const liveIds = new Set(
        visibleParticipantActivityItems.value.map((item) => item.id),
      );

      for (const item of visibleParticipantActivityItems.value) {
        if (item.status === "running") {
          nextCollapsed.delete(item.id);
          continue;
        }
        if (nextManual.has(item.id)) continue;
        nextCollapsed.add(item.id);
      }
      for (const key of nextManual) {
        if (!liveIds.has(key)) nextManual.delete(key);
      }
      setCollapsedActivityIds(nextCollapsed);
      manuallyExpandedParticipantActivityKeys.value = nextManual;
    },
    { flush: "post", immediate: true },
  );

  function selectActivity(id: string) {
    selectedActivityId.value = id;
    activityAutoScrollEnabled.value = true;
    activityLastScrollTop.value = 0;
    scrollActivityPaneToBottom({ force: true });
  }

  function participantActivityKey(participant: Participant) {
    if (participant.kind === "team_orchestrator") {
      const teamName = (participant.teamName || participant.mentionName)
        .trim()
        .toLowerCase();
      return `team:${teamName}:orchestrator`;
    }
    return `specialist:${participant.routeName.trim().toLowerCase()}`;
  }

  function activityItemKey(item: SpecialistActivityItem) {
    const team = (item.team || "").trim();
    const name = item.name.trim();
    const teamConfig = teamsByName.value.get(team.toLowerCase());
    const orchestrator = teamConfig
      ? teamOrchestratorDisplayName(teamConfig).toLowerCase()
      : "";
    if (
      team &&
      (name.toLowerCase() === "orchestrator" ||
        name.toLowerCase() === orchestrator)
    ) {
      return `team:${team.toLowerCase()}:orchestrator`;
    }
    if (item.isOrchestrator && team) {
      return `team:${team.toLowerCase()}:orchestrator`;
    }
    return `specialist:${name.toLowerCase()}`;
  }

  function isChildActivityOf(
    parent: SpecialistActivityItem,
    child: SpecialistActivityItem,
  ) {
    return Boolean(
      parent.callId &&
      child.parentCallId &&
      child.parentCallId.trim() === parent.callId.trim(),
    );
  }

  function directChildActivityItems(parent: SpecialistActivityItem) {
    return sortActivityItems(
      runActivityItems.value.filter((candidate) =>
        isChildActivityOf(parent, candidate),
      ),
    );
  }

  function participantActivityDescendantItems(participant: Participant) {
    const roots = participantActivityItems(participant);
    if (!roots.length) return [];

    const seen = new Set(roots.map((item) => item.id));
    const items = [...roots];
    let added = true;
    while (added) {
      added = false;
      for (const candidate of runActivityItems.value) {
        if (seen.has(candidate.id)) continue;
        if (items.some((item) => isChildActivityOf(item, candidate))) {
          seen.add(candidate.id);
          items.push(candidate);
          added = true;
        }
      }
    }

    return sortActivityItems(items);
  }

  function participantToolHistory(
    participant: Participant,
  ): ParticipantToolCall[] {
    const items = participantActivityDescendantItems(participant);
    const calls: ParticipantToolCall[] = [];
    for (const item of items) {
      for (const entry of item.toolEntries) {
        calls.push({
          id: `${item.id}:${entry.id}`,
          title: entry.title || "Tool call",
          args: entry.args || "",
          output: entry.content || entry.data || "",
          createdAt: entry.createdAt,
          createdAtMs: safeTimestampMs(entry.createdAt),
          agentName: item.name,
          status: item.status,
        });
      }
    }
    return calls.sort((a, b) => {
      if (a.createdAtMs !== b.createdAtMs) return a.createdAtMs - b.createdAtMs;
      return a.id.localeCompare(b.id);
    });
  }

  function participantLastToolCall(
    participant: Participant,
  ): ParticipantToolCall | null {
    const history = participantToolHistory(participant);
    return history.length ? history[history.length - 1] : null;
  }

  function hasDelegatedActivityForMessage(messageId: string) {
    return visibleParticipantActivityItemsForMessage(messageId).length > 0;
  }

  function participantActivityItems(participant: Participant) {
    const key = participantActivityKey(participant);
    return runActivityItems.value.filter(
      (item) => activityItemKey(item) === key,
    );
  }

  const selectedParticipantActivity = computed(() => {
    const key = selectedParticipantActivityName.value;
    if (!key) return null;
    return (
      participantList.value.find(
        (participant) => participantActivityKey(participant) === key,
      ) || null
    );
  });

  const selectedParticipantActivityItems = computed(() => {
    const participant = selectedParticipantActivity.value;
    return participant ? participantActivityDescendantItems(participant) : [];
  });

  function participantActivityGroupForItem(
    participant: Participant,
    item: SpecialistActivityItem,
    seen = new Set<string>(),
  ): ParticipantActivityGroup {
    seen.add(item.id);
    const children = directChildActivityItems(item)
      .filter((child) => !seen.has(child.id))
      .map((child) =>
        participantActivityGroupForItem(participant, child, new Set(seen)),
      );
    return {
      participant,
      item,
      children,
      running:
        item.status === "running" || children.some((child) => child.running),
      collapsed: isActivityCollapsed(item.id),
    };
  }

  function participantActivityGroups(participant: Participant) {
    const directItems = participantActivityItems(participant);
    const childCallIds = new Set(
      directItems
        .map((item) => item.parentCallId?.trim())
        .filter((parentCallId): parentCallId is string =>
          Boolean(parentCallId),
        ),
    );
    return directItems
      .filter((item) => !item.callId || !childCallIds.has(item.callId.trim()))
      .map((item) => participantActivityGroupForItem(participant, item));
  }

  const participantActivityGroupsByKey = computed(() => {
    const groups: Record<string, ParticipantActivityGroup[]> = {};
    for (const participant of participantList.value) {
      const activityGroups = participantActivityGroups(participant);
      if (activityGroups.length) {
        groups[participantActivityKey(participant)] = activityGroups;
      }
    }
    return groups;
  });

  function participantActivityGroupsFor(participant: Participant) {
    return (
      participantActivityGroupsByKey.value[
        participantActivityKey(participant)
      ] || []
    );
  }

  function participantActivityGroupKey(group: ParticipantActivityGroup) {
    return group.item.id;
  }

  function participantActivityGroupPrimaryItem(
    group: ParticipantActivityGroup,
  ) {
    return group.item;
  }

  function toggleParticipantActivityGroup(group: ParticipantActivityGroup) {
    const item = participantActivityGroupPrimaryItem(group);
    const key = participantActivityGroupKey(group);
    if (isActivityCollapsed(item.id)) {
      expandActivity(item.id);
      manuallyExpandedParticipantActivityKeys.value = new Set([
        ...manuallyExpandedParticipantActivityKeys.value,
        key,
      ]);
    } else {
      collapseActivity(item.id);
      const next = new Set(manuallyExpandedParticipantActivityKeys.value);
      next.delete(key);
      manuallyExpandedParticipantActivityKeys.value = next;
    }
  }

  function openParticipantActivity(participant: Participant) {
    selectedParticipantActivityName.value = participantActivityKey(participant);
    activityAutoScrollEnabled.value = true;
    activityLastScrollTop.value = 0;
    nextTick(() => {
      scrollActivityPaneToBottom({ force: true, behavior: "auto" });
    });
  }

  function closeParticipantActivity() {
    selectedParticipantActivityName.value = null;
  }

  function activityStatusClasses(item: SpecialistActivityItem) {
    return {
      "activity-status--running": item.status === "running",
      "activity-status--done": item.status === "done",
      "activity-status--error": item.status === "error",
      "activity-status--idle": item.status === "idle",
    };
  }

  function activityMonitorRowClasses(item: SpecialistActivityItem) {
    return {
      "activity-monitor-row--selected":
        selectedActivityItem.value?.id === item.id,
      "activity-monitor-row--running": item.status === "running",
      "activity-monitor-row--error": item.status === "error",
    };
  }

  function participantIsActive(participant: Participant) {
    const key = participantActivityKey(participant);

    // Find the currently streaming assistant message to determine who is live.
    const streamingMsg = activeMessages.value.find(
      (m) => m.role === "assistant" && m.streaming,
    );

    if (streamingMsg) {
      const liveTeam = selectedTeam.value.trim();
      const liveAgent = (streamingMsg.agentName || streamingMsg.agent || "")
        .trim()
        .toLowerCase();
      const liveTeamConfig = teamsByName.value.get(liveTeam.toLowerCase());
      const liveTeamOrchestrator = liveTeamConfig
        ? teamOrchestratorDisplayName(liveTeamConfig).toLowerCase()
        : "";
      const liveKey =
        liveTeam &&
        (liveAgent === liveTeamOrchestrator || liveAgent === "orchestrator")
          ? `team:${liveTeam.toLowerCase()}:orchestrator`
          : `specialist:${(
              liveAgent ||
              selectedSpecialist.value ||
              "orchestrator"
            ).toLowerCase()}`;

      // During streaming, only the agent whose name matches is live.
      // Never mark orchestrator live just because runActivityCounts > 0 here —
      // that count includes the specialist itself and causes false positives.
      return liveKey === key;
    }

    // No active stream: fall back to agent-thread activity counts.
    if (
      participant.kind === "specialist" &&
      participant.routeName.toLowerCase() === "orchestrator"
    ) {
      return runActivityCounts.value.running > 0;
    }
    return visibleParticipantActivityItems.value.some(
      (item) => item.status === "running" && activityItemKey(item) === key,
    );
  }

  function participantStatusLabel(participant: Participant) {
    const active = participantIsActive(participant);
    if (active) return "Live";
    if (
      participant.kind === "specialist" &&
      participant.routeName.toLowerCase() === "orchestrator"
    ) {
      const label = runActivityStateLabel.value;
      return label && label.toLowerCase() !== "completed" ? label : "Idle";
    }
    const key = participantActivityKey(participant);
    const item = runActivityItems.value.find(
      (activity) => activityItemKey(activity) === key,
    );
    if (!item) return "Idle";
    const lbl = item.statusLabel;
    return lbl && lbl.toLowerCase() !== "completed" ? lbl : "Idle";
  }

  function participantRowClasses(participant: Participant) {
    return {
      "participant-row--active": participantIsActive(participant),
    };
  }

  function participantDotClasses(participant: Participant) {
    const active = participantIsActive(participant);
    return {
      "participant-dot--active": active,
      "participant-dot--idle": !active,
    };
  }

  const cockpitTimelineItems = computed(() =>
    timelineItems(runActivityItems.value, cockpitTimelineNowMs.value),
  );
  const hasLiveCockpitTimelineItems = computed(() =>
    cockpitTimelineItems.value.some((item) => item.status === "running"),
  );
  const cockpitTimelineView = computed(() =>
    cockpitTimeline(cockpitTimelineItems.value, cockpitTimelineNowMs.value),
  );
  const cockpitTimelineTicks = computed(() => cockpitTimelineView.value.ticks);
  const cockpitTimelineLanes = computed(() => cockpitTimelineView.value.lanes);
  const cockpitContextPercent = computed(() =>
    contextPercent(sessionContextMetrics.value),
  );
  const cockpitContextDegrees = computed(
    () => `${cockpitContextPercent.value * 3.6}deg`,
  );
  const cockpitContextLabel = computed(() =>
    contextLabel(sessionContextMetrics.value),
  );
  const cockpitContextLegend = computed(() =>
    contextLegend(sessionContextMetrics.value),
  );
  const cockpitContextGradient = computed(() =>
    contextGradient(sessionContextMetrics.value, cockpitContextLegend.value),
  );
  const cockpitContextTitle = computed(() =>
    contextTitle(sessionContextMetrics.value, cockpitContextLegend.value),
  );

  function stopCockpitTimelineLiveUpdates() {
    if (cockpitTimelineLiveInterval == null) return;
    if (isBrowser) window.clearInterval(cockpitTimelineLiveInterval);
    cockpitTimelineLiveInterval = null;
  }

  function startCockpitTimelineLiveUpdates() {
    cockpitTimelineNowMs.value = Date.now();
    if (!isBrowser || cockpitTimelineLiveInterval != null) return;
    cockpitTimelineLiveInterval = window.setInterval(() => {
      cockpitTimelineNowMs.value = Date.now();
    }, COCKPIT_TIMELINE_LIVE_UPDATE_MS);
  }

  watch(
    hasLiveCockpitTimelineItems,
    (hasLiveItems) => {
      if (hasLiveItems) {
        startCockpitTimelineLiveUpdates();
      } else {
        cockpitTimelineNowMs.value = Date.now();
        stopCockpitTimelineLiveUpdates();
      }
    },
    { immediate: true, flush: "post" },
  );

  // The previous conversation's drawer and selection describe another run.
  watch(activeSessionId, () => {
    selectedParticipantActivityName.value = null;
    selectedActivityId.value = null;
  });

  // This composable owns the live clock, so it stops it with its scope.
  if (getCurrentScope()) onScopeDispose(stopCockpitTimelineLiveUpdates);

  return {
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
    selectedActivityThoughtSummaries,
    stopCockpitTimelineLiveUpdates,
    stopAllActivityTimers: stopCockpitTimelineLiveUpdates,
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
    participantToolHistory,
    participantLastToolCall,
    closeParticipantActivity,
    activityStatusClasses,
    activityMonitorRowClasses,
    selectActivity,
  };
}
