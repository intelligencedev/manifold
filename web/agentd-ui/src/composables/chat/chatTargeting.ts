import { computed, nextTick, ref, watch } from "vue";
import type { Ref } from "vue";
import type { ChatSessionMeta } from "@/types/chat";
import type { DropdownOption } from "@/types/dropdown";
import type { Agent, AgentTeam } from "@/api/client";

type RefValue<T> = Ref<T>;

type ActiveChatTarget = {
  agent: string;
  team: string;
};

type AgentDefaults = {
  agentName: string;
  model: string;
};

export type Participant = {
  id: string;
  name: string;
  model: string;
  kind: "agent" | "team_orchestrator";
  routeName: string;
  mentionName: string;
  teamName?: string;
};

export function useChatTargeting({
  activeSessionId,
  sessions,
  teams,
  teamsReady,
  agents,
  draft,
  composer,
  autoSizeComposer,
  sessionAgentDefaults,
  updateSessionActiveTarget,
}: {
  activeSessionId: RefValue<string>;
  sessions: RefValue<ChatSessionMeta[]>;
  teams: RefValue<AgentTeam[]>;
  teamsReady: RefValue<boolean>;
  agents: RefValue<Agent[]>;
  draft: RefValue<string>;
  composer: RefValue<HTMLTextAreaElement | null>;
  autoSizeComposer: () => void;
  sessionAgentDefaults: RefValue<AgentDefaults>;
  updateSessionActiveTarget: (
    sessionId: string,
    agent: string,
    team: string,
  ) => Promise<ChatSessionMeta | null | undefined>;
}) {
  const selectedTeamBySession = ref<Record<string, string>>({});
  const selectedAgentBySession = ref<Record<string, string>>({});
  const mentionQuery = ref("");
  const mentionTokenStart = ref<number | null>(null);
  const mentionTokenEnd = ref<number | null>(null);
  const mentionActiveIndex = ref(0);

  const agentsByName = computed(() => {
    const map = new Map<string, Agent>();
    agents.value.forEach((agent) => {
      const key = agent.name?.trim().toLowerCase();
      if (key) map.set(key, agent);
    });
    return map;
  });

  const teamsByName = computed(() => {
    const map = new Map<string, AgentTeam>();
    teams.value.forEach((team) => {
      const key = team.name?.trim().toLowerCase();
      if (key) map.set(key, team);
    });
    return map;
  });

  const teamOptions = computed<DropdownOption[]>(() => {
    const options = teams.value
      .map((team) => ({
        id: team.name,
        label: team.name,
        value: team.name,
      }))
      .filter((team) => (team.value || "").trim())
      .sort((a, b) =>
        a.label.localeCompare(b.label, undefined, { sensitivity: "base" }),
      );
    return [{ id: "", label: "All participants", value: "" }, ...options];
  });

  function hasSessionOverride(map: Record<string, string>, sessionId: string) {
    return Object.prototype.hasOwnProperty.call(map, sessionId);
  }

  function normalizeAgentTarget(value?: string | null) {
    return (value || "orchestrator").trim() || "orchestrator";
  }

  function normalizeTeamTarget(value?: string | null) {
    return (value || "").trim();
  }

  function sessionMetaForId(sessionId: string) {
    return sessions.value.find((session) => session.id === sessionId) || null;
  }

  function persistedAgentForSession(sessionId: string) {
    return normalizeAgentTarget(
      sessionMetaForId(sessionId)?.activeAgent,
    );
  }

  function persistedTeamForSession(sessionId: string) {
    return normalizeTeamTarget(sessionMetaForId(sessionId)?.activeTeam);
  }

  function persistedTargetForSession(sessionId: string): ActiveChatTarget {
    return {
      agent: persistedAgentForSession(sessionId),
      team: persistedTeamForSession(sessionId),
    };
  }

  function targetEquals(a: ActiveChatTarget, b: ActiveChatTarget) {
    return a.agent === b.agent && a.team === b.team;
  }

  function setSelectedAgentOverride(
    sessionId: string,
    agent: string | null,
  ) {
    const next = { ...selectedAgentBySession.value };
    if (agent === null) delete next[sessionId];
    else next[sessionId] = normalizeAgentTarget(agent);
    selectedAgentBySession.value = next;
  }

  function setSelectedTeamOverride(sessionId: string, team: string | null) {
    const next = { ...selectedTeamBySession.value };
    if (team === null) delete next[sessionId];
    else next[sessionId] = normalizeTeamTarget(team);
    selectedTeamBySession.value = next;
  }

  function currentTargetForSession(sessionId: string): ActiveChatTarget {
    return {
      agent: hasSessionOverride(
        selectedAgentBySession.value,
        sessionId,
      )
        ? normalizeAgentTarget(
            selectedAgentBySession.value[sessionId],
          )
        : persistedAgentForSession(sessionId),
      team: hasSessionOverride(selectedTeamBySession.value, sessionId)
        ? normalizeTeamTarget(selectedTeamBySession.value[sessionId])
        : persistedTeamForSession(sessionId),
    };
  }

  const selectedAgent = computed({
    get: () => {
      const sessionId = activeSessionId.value;
      if (!sessionId) return "orchestrator";
      return currentTargetForSession(sessionId).agent;
    },
    set: (value: string) => {
      const sessionId = activeSessionId.value;
      if (!sessionId) return;
      setSelectedAgentOverride(sessionId, value);
    },
  });

  const selectedTeam = computed({
    get: () => {
      const sessionId = activeSessionId.value;
      if (!sessionId) return "";
      return currentTargetForSession(sessionId).team;
    },
    set: (value: string) => {
      const sessionId = activeSessionId.value;
      if (!sessionId) return;
      setSelectedTeamOverride(sessionId, value);
    },
  });

  const selectedTeamConfig = computed(() => {
    const name = (selectedTeam.value || "").trim().toLowerCase();
    if (!name) return null;
    return teamsByName.value.get(name) || null;
  });

  const selectedTeamMembers = computed(() => {
    const team = selectedTeamConfig.value;
    if (!team) return new Set<string>();
    return new Set(
      (team.members || [])
        .map((member) => member.trim().toLowerCase())
        .filter(Boolean),
    );
  });

  function closeMentionMenu() {
    mentionQuery.value = "";
    mentionTokenStart.value = null;
    mentionTokenEnd.value = null;
    mentionActiveIndex.value = 0;
  }

  function teamOrchestratorName(team: AgentTeam) {
    return (team.orchestratorName || "").trim();
  }

  function teamOrchestratorDisplayName(team: AgentTeam) {
    const orchestrator = teamOrchestratorName(team);
    if (orchestrator) return orchestrator;
    const trimmed = (team.name || "").trim();
    return trimmed ? `${trimmed} orchestrator` : "Team orchestrator";
  }

  function teamOrchestratorModel(team: AgentTeam) {
    const orchestrator = teamOrchestratorName(team);
    if (orchestrator) {
      return (
        (
          agentsByName.value.get(orchestrator.toLowerCase())?.model || ""
        ).trim() || ""
      );
    }
    return sessionAgentDefaults.value.model || "";
  }

  function agentParticipant(
    name: string,
    model?: string,
  ): Participant | null {
    const trimmed = (name || "").trim();
    if (!trimmed) return null;
    return {
      id: `agent:${trimmed.toLowerCase()}`,
      name: trimmed,
      model: (model || "").trim(),
      kind: "agent",
      routeName: trimmed,
      mentionName: trimmed,
    };
  }

  function teamOrchestratorParticipant(
    team: AgentTeam,
  ): Participant | null {
    const name = (team.name || "").trim();
    if (!name) return null;
    return {
      id: `team:${name.toLowerCase()}:orchestrator`,
      name: teamOrchestratorDisplayName(team),
      model: teamOrchestratorModel(team),
      kind: "team_orchestrator",
      routeName: "orchestrator",
      mentionName: name,
      teamName: name,
    };
  }

  function dedupeParticipants(participants: Participant[]) {
    const list: Participant[] = [];
    const seen = new Set<string>();
    for (const participant of participants) {
      if (seen.has(participant.id)) continue;
      seen.add(participant.id);
      list.push(participant);
    }
    return list;
  }

  const participantList = computed<Participant[]>(() => {
    const list: Participant[] = [];
    const add = (participant: Participant | null) => {
      if (participant) list.push(participant);
    };
    const selectedTeamValue = selectedTeamConfig.value;
    if (selectedTeamValue) {
      add(teamOrchestratorParticipant(selectedTeamValue));
      const orchestrator =
        teamOrchestratorName(selectedTeamValue).toLowerCase();
      const members = (selectedTeamValue.members || [])
        .map((name) => name.trim())
        .filter(Boolean)
        .sort((a, b) => a.localeCompare(b, undefined, { sensitivity: "base" }));
      for (const name of members) {
        if (name.toLowerCase() === "orchestrator") continue;
        if (orchestrator && name.toLowerCase() === orchestrator) continue;
        const agent = agentsByName.value.get(name.toLowerCase());
        if (agent?.paused) continue;
        add(
          agentParticipant(
            agent?.name || name,
            agent?.model || "",
          ),
        );
      }
      return dedupeParticipants(list);
    }

    const orchestratorModel =
      agentsByName.value.get("orchestrator")?.model?.trim() ||
      sessionAgentDefaults.value.model ||
      "";
    const orchestratorAgent = agentsByName.value.get("orchestrator");
    if (!orchestratorAgent?.paused) {
      add(agentParticipant("orchestrator", orchestratorModel));
    }
    const extras = agents.value
      .filter((agent) => !agent.paused)
      .map((agent) => ({
        name: (agent.name || "").trim(),
        model: (agent.model || "").trim(),
      }))
      .filter(
        (agent) =>
          agent.name && agent.name.toLowerCase() !== "orchestrator",
      )
      .sort((a, b) =>
        a.name.localeCompare(b.name, undefined, { sensitivity: "base" }),
      );
    extras.forEach((agent) =>
      add(agentParticipant(agent.name, agent.model)),
    );
    return dedupeParticipants(list);
  });

  const mentionParticipantList = computed<Participant[]>(() => {
    const participants = [...participantList.value];
    if (!selectedTeamConfig.value) {
      const teamParticipants = teams.value
        .map((team) => teamOrchestratorParticipant(team))
        .filter((team): team is Participant => Boolean(team))
        .sort((a, b) =>
          a.mentionName.localeCompare(b.mentionName, undefined, {
            sensitivity: "base",
          }),
        );
      return dedupeParticipants([...teamParticipants, ...participants]);
    }
    return dedupeParticipants(participants);
  });

  const mentionCandidates = computed<Participant[]>(() => {
    const query = (mentionQuery.value || "").trim().toLowerCase();
    const base = mentionParticipantList.value;
    if (!query) return base;
    return base.filter(
      (participant) =>
        participant.name.toLowerCase().includes(query) ||
        participant.mentionName.toLowerCase().includes(query),
    );
  });

  const mentionMenuOpen = computed(() => {
    if (!activeSessionId.value) return false;
    return mentionTokenStart.value != null && mentionTokenEnd.value != null;
  });

  const chatMentionTargets = computed(() => {
    const teamTargets = teams.value
      .map((team) => (team.name || "").trim())
      .filter(Boolean)
      .map((name) => ({ kind: "team" as const, name }));
    const agentTargets = agents.value
      .filter((agent) => !agent.paused)
      .map((agent) => (agent.name || "").trim())
      .filter(Boolean)
      .map((name) => ({ kind: "agent" as const, name }));
    return [...teamTargets, ...agentTargets];
  });

  function updateMentionState() {
    const el = composer.value;
    if (!el) return;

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

    if (!token.startsWith("@")) {
      closeMentionMenu();
      return;
    }

    const lastAt = token.lastIndexOf("@");
    const start = tokenStart + lastAt;
    const query = before.slice(start + 1);
    if (/\s/.test(query)) {
      closeMentionMenu();
      return;
    }

    const previousStart = mentionTokenStart.value;
    const previousQuery = mentionQuery.value;
    mentionTokenStart.value = start;
    mentionTokenEnd.value = cursor;
    mentionQuery.value = query;
    if (previousStart !== start || previousQuery !== query) {
      mentionActiveIndex.value = 0;
    }
  }

  function selectMentionCandidate(participant: Participant) {
    const start = mentionTokenStart.value;
    const end = mentionTokenEnd.value;
    if (start == null || end == null) return;

    const value = draft.value || "";
    const before = value.slice(0, start);
    const after = value.slice(end);
    const insert = `@${participant.mentionName} `;

    if (participant.kind === "team_orchestrator") {
      selectedTeam.value = participant.teamName || participant.mentionName;
      selectedAgent.value = "orchestrator";
    } else {
      selectedAgent.value = participant.routeName || participant.name;
    }

    draft.value = `${before}${insert}${after}`;
    closeMentionMenu();

    nextTick(() => {
      const el = composer.value;
      if (!el) return;
      el.focus();
      const position = (before + insert).length;
      el.setSelectionRange(position, position);
      autoSizeComposer();
    });
  }

  async function persistActiveTarget(
    sessionId: string,
    target: ActiveChatTarget,
  ) {
    try {
      const updated = await updateSessionActiveTarget(
        sessionId,
        target.agent,
        target.team,
      );
      const latest = currentTargetForSession(sessionId);
      if (
        targetEquals(latest, target) &&
        targetEquals(
          {
            agent: normalizeAgentTarget(updated?.activeAgent),
            team: normalizeTeamTarget(updated?.activeTeam),
          },
          target,
        )
      ) {
        setSelectedAgentOverride(sessionId, null);
        setSelectedTeamOverride(sessionId, null);
      }
    } catch (error) {
      console.warn("Failed to persist chat active target:", error);
    }
  }

  function resolveAgentContext() {
    const selected = (selectedAgent.value || "orchestrator").trim();
    const fallback = sessionAgentDefaults.value;
    const team = selectedTeamConfig.value;
    const agentName =
      team && selected.toLowerCase() === "orchestrator"
        ? teamOrchestratorDisplayName(team)
        : selected || fallback.agentName || "Agent";
    const teamModel =
      team && selected.toLowerCase() === "orchestrator"
        ? teamOrchestratorModel(team)
        : "";
    const agent = agentsByName.value.get(agentName.toLowerCase());
    const agentModel =
      teamModel || (agent?.model || "").trim() || fallback.model || "";
    return { agentName, agentModel };
  }

  function setSelectedTeamValue(value: string) {
    selectedTeam.value = value;
  }

  watch([selectedTeam, teamsReady], ([teamName, ready]) => {
    if (!ready) return;
    const name = (teamName || "").trim();
    if (!name) return;
    if (!teamsByName.value.has(name.toLowerCase())) {
      selectedTeam.value = "";
    }
  });

  watch(
    [selectedTeam, selectedAgent, selectedTeamMembers, teamsReady],
    () => {
      if (!teamsReady.value) return;
      if (!selectedTeam.value) return;
      const selected = (selectedAgent.value || "").trim();
      if (!selected || selected.toLowerCase() === "orchestrator") return;
      if (!selectedTeamMembers.value.has(selected.toLowerCase())) {
        selectedAgent.value = "orchestrator";
      }
    },
  );

  watch(
    [activeSessionId, selectedTeam, selectedAgent],
    ([sessionId, team, agent], [previousSessionId]) => {
      if (!sessionId || sessionId !== previousSessionId) return;
      const nextTarget: ActiveChatTarget = {
        agent: normalizeAgentTarget(agent),
        team: normalizeTeamTarget(team),
      };
      const persistedTarget = persistedTargetForSession(sessionId);
      if (targetEquals(nextTarget, persistedTarget)) return;
      void persistActiveTarget(sessionId, nextTarget);
    },
    { flush: "post" },
  );

  watch(
    sessions,
    (next) => {
      const keep = new Set(next.map((session) => session.id));

      const agentCurrent = selectedAgentBySession.value;
      let agentChanged = false;
      const agentPruned: Record<string, string> = {};
      for (const [id, value] of Object.entries(agentCurrent)) {
        if (keep.has(id)) {
          agentPruned[id] = value;
        } else {
          agentChanged = true;
        }
      }
      if (agentChanged) {
        selectedAgentBySession.value = agentPruned;
      }

      const teamCurrent = selectedTeamBySession.value;
      let teamChanged = false;
      const teamPruned: Record<string, string> = {};
      for (const [id, value] of Object.entries(teamCurrent)) {
        if (keep.has(id)) {
          teamPruned[id] = value;
        } else {
          teamChanged = true;
        }
      }
      if (teamChanged) {
        selectedTeamBySession.value = teamPruned;
      }
    },
    { flush: "post" },
  );

  return {
    teamOptions,
    teamsByName,
    selectedAgent,
    selectedTeam,
    selectedTeamConfig,
    mentionMenuOpen,
    mentionCandidates,
    mentionActiveIndex,
    selectMentionCandidate,
    updateMentionState,
    closeMentionMenu,
    chatMentionTargets,
    participantList,
    resolveAgentContext,
    setSelectedTeamValue,
    teamOrchestratorDisplayName,
  };
}
