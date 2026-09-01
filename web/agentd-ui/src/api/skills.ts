import { baseURL } from "@/api/client";

export interface SkillSummary {
  skillId: string;
  name: string;
  description: string;
  source: string;
  /** "state" for skills that run through the SKILL.state loop; empty otherwise. */
  executionMode: string;
  /** Declared execution-state fields, present only for state-mode skills. */
  stateFields: string[];
}

interface SkillSummaryPayload {
  skill_id?: string;
  name?: string;
  description?: string;
  source?: string;
  execution_mode?: string;
  state_fields?: string[];
}

function normalize(row: SkillSummaryPayload): SkillSummary | null {
  const skillId = (row.skill_id || "").trim();
  if (!skillId) return null;
  return {
    skillId,
    name: (row.name || skillId).trim(),
    description: (row.description || "").trim(),
    source: (row.source || "").trim(),
    executionMode: (row.execution_mode || "").trim(),
    stateFields: Array.isArray(row.state_fields) ? row.state_fields : [],
  };
}

/**
 * Lists the skills available to a project. Skills resolve from the project
 * directory, so an empty project id yields an empty list rather than an error.
 */
export async function listSkills(
  projectId: string,
  fetchImpl: typeof fetch = fetch,
): Promise<SkillSummary[]> {
  const id = (projectId || "").trim();
  if (!id) return [];

  const response = await fetchImpl(
    `${baseURL}/api/skills?project_id=${encodeURIComponent(id)}`,
    { credentials: "include" },
  );
  if (!response.ok) {
    if (response.status === 404) return [];
    throw new Error(`skills request failed (${response.status})`);
  }
  const body = (await response.json().catch(() => ({}))) as {
    skills?: SkillSummaryPayload[];
  };
  return (body.skills || []).flatMap((row) => {
    const skill = normalize(row);
    return skill ? [skill] : [];
  });
}
