import type {
  Agent,
  AgentProviderDefaults,
  AgentTeam,
} from "@/api/client";

const fallbackProviderNames = [
  "openai",
  "openai-account",
  "anthropic",
  "anthropic-account",
  "google",
  "local",
];

// providerNames lists the providers a agent (or any per-feature LLM
// client) can select: the keys of /agents/defaults, or a built-in list
// while those defaults are unavailable.
export function providerNames(
  defaults: Record<string, AgentProviderDefaults> | undefined | null,
): string[] {
  if (defaults && typeof defaults === "object") {
    return Object.keys(defaults).sort();
  }
  return [...fallbackProviderNames];
}

function normalizedName(name: string): string {
  return name.trim().toLowerCase();
}

function hasName(names: string[], name: string): boolean {
  const normalized = normalizedName(name);
  return names.some((candidate) => normalizedName(candidate) === normalized);
}

export function mergeAgent(
  current: Agent[] | undefined,
  saved: Agent,
): Agent[] {
  const next = [...(current ?? [])];
  const name = normalizedName(saved.name);
  const index = next.findIndex(
    (agent) => normalizedName(agent.name) === name,
  );

  if (index === -1) {
    next.push(saved);
  } else {
    next[index] = saved;
  }

  return next;
}

export function removeAgent(
  current: Agent[] | undefined,
  name: string,
): Agent[] {
  const normalized = normalizedName(name);
  return (current ?? []).filter(
    (agent) => normalizedName(agent.name) !== normalized,
  );
}

export function mergeTeam(
  current: AgentTeam[] | undefined,
  saved: AgentTeam,
): AgentTeam[] {
  const next = [...(current ?? [])];
  const name = normalizedName(saved.name);
  const index = next.findIndex((team) => normalizedName(team.name) === name);

  if (index === -1) {
    next.push(saved);
  } else {
    next[index] = saved;
  }

  return next;
}

export function removeTeam(
  current: AgentTeam[] | undefined,
  name: string,
): AgentTeam[] {
  const normalized = normalizedName(name);
  return (current ?? []).filter(
    (team) => normalizedName(team.name) !== normalized,
  );
}

export function reconcileTeamMembership(
  current: AgentTeam[] | undefined,
  agent: Agent,
): AgentTeam[] {
  const selectedTeams = agent.teams ?? [];

  return (current ?? []).map((team) => {
    const members = team.members.filter(
      (member) => normalizedName(member) !== normalizedName(agent.name),
    );
    if (hasName(selectedTeams, team.name)) {
      members.push(agent.name);
    }
    if (
      members.length === team.members.length &&
      members.every((member, index) => member === team.members[index])
    ) {
      return team;
    }
    return { ...team, members };
  });
}

export function removeAgentFromTeams(
  current: AgentTeam[] | undefined,
  agentName: string,
): AgentTeam[] {
  return (current ?? []).map((team) => {
    const members = team.members.filter(
      (member) => normalizedName(member) !== normalizedName(agentName),
    );
    return members.length === team.members.length ? team : { ...team, members };
  });
}

export function reconcileAgentTeamMembership(
  current: Agent[] | undefined,
  team: AgentTeam,
): Agent[] {
  const memberNames = new Set(team.members.map(normalizedName));

  return (current ?? []).map((agent) => {
    const teams = (agent.teams ?? []).filter(
      (name) => normalizedName(name) !== normalizedName(team.name),
    );
    if (memberNames.has(normalizedName(agent.name))) {
      teams.push(team.name);
    }
    if (
      teams.length === (agent.teams ?? []).length &&
      teams.every((name, index) => name === agent.teams?.[index])
    ) {
      return agent;
    }
    return { ...agent, teams };
  });
}

export function removeTeamFromAgents(
  current: Agent[] | undefined,
  teamName: string,
): Agent[] {
  return (current ?? []).map((agent) => {
    const teams = (agent.teams ?? []).filter(
      (name) => normalizedName(name) !== normalizedName(teamName),
    );
    return teams.length === (agent.teams ?? []).length
      ? agent
      : { ...agent, teams };
  });
}

export function agentDeletionBlockReason(
  agent: Agent,
  teams: AgentTeam[],
): string | undefined {
  if (normalizedName(agent.name) === "orchestrator") {
    return "The built-in orchestrator cannot be deleted.";
  }

  const owningTeam = teams.find(
    (team) =>
      normalizedName(team.orchestratorName ?? "") ===
      normalizedName(agent.name),
  );
  if (owningTeam) {
    return `Reassign or delete team ${owningTeam.name} before deleting its orchestrator.`;
  }

  return undefined;
}
