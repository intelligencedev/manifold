import { describe, expect, it } from "vitest";
import type { Agent, AgentTeam } from "@/api/client";
import {
  mergeAgent,
  reconcileAgentTeamMembership,
  reconcileTeamMembership,
  removeAgent,
  removeAgentFromTeams,
  removeTeam,
  removeTeamFromAgents,
  agentDeletionBlockReason,
} from "@/utils/agents";

function agent(name: string, model = "old-model"): Agent {
  return {
    name,
    baseURL: "https://example.test/v1",
    model,
    enableTools: false,
    paused: false,
  };
}

function team(name: string, members: string[] = []): AgentTeam {
  return {
    name,
    members,
  };
}

describe("mergeAgent", () => {
  it("adds a newly saved agent to an existing list", () => {
    const saved = agent("writer", "new-model");

    expect(mergeAgent([agent("coder")], saved)).toEqual([
      agent("coder"),
      saved,
    ]);
  });

  it("replaces an existing agent case-insensitively", () => {
    const saved = agent(" Writer ", "new-model");

    expect(mergeAgent([agent("writer")], saved)).toEqual([saved]);
  });

  it("does not mutate the cached list", () => {
    const current = [agent("coder")];

    mergeAgent(current, agent("writer"));

    expect(current).toEqual([agent("coder")]);
  });
});

describe("agent and team cache reconciliation", () => {
  it("removes a deleted agent and its team memberships immediately", () => {
    expect(
      removeAgent([agent("writer"), agent("coder")], "WRITER"),
    ).toEqual([agent("coder")]);
    expect(
      removeAgentFromTeams(
        [team("content", ["writer", "coder"])],
        "writer",
      ),
    ).toEqual([team("content", ["coder"])]);
  });

  it("reconciles membership after saving a agent", () => {
    const saved = { ...agent("writer"), teams: ["content"] };

    expect(
      reconcileTeamMembership(
        [team("content"), team("engineering", ["writer"])],
        saved,
      ),
    ).toEqual([team("content", ["writer"]), team("engineering")]);
  });

  it("reconciles agent cards after saving or deleting a team", () => {
    const agents = [
      { ...agent("writer"), teams: ["old-team"] },
      agent("coder"),
    ];

    expect(
      reconcileAgentTeamMembership(
        agents,
        team("content", ["writer", "coder"]),
      ),
    ).toEqual([
      { ...agent("writer"), teams: ["old-team", "content"] },
      { ...agent("coder"), teams: ["content"] },
    ]);
    expect(removeTeamFromAgents(agents, "old-team")).toEqual([
      { ...agent("writer"), teams: [] },
      agent("coder"),
    ]);
  });

  it("removes a deleted team case-insensitively", () => {
    expect(
      removeTeam([team("Content"), team("Engineering")], "content"),
    ).toEqual([team("Engineering")]);
  });

  it("explains when a agent cannot be deleted", () => {
    expect(agentDeletionBlockReason(agent("orchestrator"), [])).toBe(
      "The built-in orchestrator cannot be deleted.",
    );
    expect(
      agentDeletionBlockReason(agent("writer"), [
        { ...team("content", ["writer"]), orchestratorName: "writer" },
      ]),
    ).toBe("Reassign or delete team content before deleting its orchestrator.");
    expect(
      agentDeletionBlockReason(agent("writer"), []),
    ).toBeUndefined();
  });
});
