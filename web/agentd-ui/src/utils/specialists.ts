import type {
  Specialist,
  SpecialistProviderDefaults,
  SpecialistTeam,
} from "@/api/client";

const fallbackProviderNames = [
  "openai",
  "openai-account",
  "anthropic",
  "anthropic-account",
  "google",
  "local",
];

// providerNames lists the providers a specialist (or any per-feature LLM
// client) can select: the keys of /specialists/defaults, or a built-in list
// while those defaults are unavailable.
export function providerNames(
  defaults: Record<string, SpecialistProviderDefaults> | undefined | null,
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

export function mergeSpecialist(
  current: Specialist[] | undefined,
  saved: Specialist,
): Specialist[] {
  const next = [...(current ?? [])];
  const name = normalizedName(saved.name);
  const index = next.findIndex(
    (specialist) => normalizedName(specialist.name) === name,
  );

  if (index === -1) {
    next.push(saved);
  } else {
    next[index] = saved;
  }

  return next;
}

export function removeSpecialist(
  current: Specialist[] | undefined,
  name: string,
): Specialist[] {
  const normalized = normalizedName(name);
  return (current ?? []).filter(
    (specialist) => normalizedName(specialist.name) !== normalized,
  );
}

export function mergeTeam(
  current: SpecialistTeam[] | undefined,
  saved: SpecialistTeam,
): SpecialistTeam[] {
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
  current: SpecialistTeam[] | undefined,
  name: string,
): SpecialistTeam[] {
  const normalized = normalizedName(name);
  return (current ?? []).filter(
    (team) => normalizedName(team.name) !== normalized,
  );
}

export function reconcileTeamMembership(
  current: SpecialistTeam[] | undefined,
  specialist: Specialist,
): SpecialistTeam[] {
  const selectedTeams = specialist.teams ?? [];

  return (current ?? []).map((team) => {
    const members = team.members.filter(
      (member) => normalizedName(member) !== normalizedName(specialist.name),
    );
    if (hasName(selectedTeams, team.name)) {
      members.push(specialist.name);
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

export function removeSpecialistFromTeams(
  current: SpecialistTeam[] | undefined,
  specialistName: string,
): SpecialistTeam[] {
  return (current ?? []).map((team) => {
    const members = team.members.filter(
      (member) => normalizedName(member) !== normalizedName(specialistName),
    );
    return members.length === team.members.length ? team : { ...team, members };
  });
}

export function reconcileSpecialistTeamMembership(
  current: Specialist[] | undefined,
  team: SpecialistTeam,
): Specialist[] {
  const memberNames = new Set(team.members.map(normalizedName));

  return (current ?? []).map((specialist) => {
    const teams = (specialist.teams ?? []).filter(
      (name) => normalizedName(name) !== normalizedName(team.name),
    );
    if (memberNames.has(normalizedName(specialist.name))) {
      teams.push(team.name);
    }
    if (
      teams.length === (specialist.teams ?? []).length &&
      teams.every((name, index) => name === specialist.teams?.[index])
    ) {
      return specialist;
    }
    return { ...specialist, teams };
  });
}

export function removeTeamFromSpecialists(
  current: Specialist[] | undefined,
  teamName: string,
): Specialist[] {
  return (current ?? []).map((specialist) => {
    const teams = (specialist.teams ?? []).filter(
      (name) => normalizedName(name) !== normalizedName(teamName),
    );
    return teams.length === (specialist.teams ?? []).length
      ? specialist
      : { ...specialist, teams };
  });
}

export function specialistDeletionBlockReason(
  specialist: Specialist,
  teams: SpecialistTeam[],
): string | undefined {
  if (normalizedName(specialist.name) === "orchestrator") {
    return "The built-in orchestrator cannot be deleted.";
  }

  const owningTeam = teams.find(
    (team) =>
      normalizedName(team.orchestratorName ?? "") ===
      normalizedName(specialist.name),
  );
  if (owningTeam) {
    return `Reassign or delete team ${owningTeam.name} before deleting its orchestrator.`;
  }

  return undefined;
}
