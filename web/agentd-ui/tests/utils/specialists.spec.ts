import { describe, expect, it } from "vitest";
import type { Specialist, SpecialistTeam } from "@/api/client";
import {
  mergeSpecialist,
  reconcileSpecialistTeamMembership,
  reconcileTeamMembership,
  removeSpecialist,
  removeSpecialistFromTeams,
  removeTeam,
  removeTeamFromSpecialists,
  specialistDeletionBlockReason,
} from "@/utils/specialists";

function specialist(name: string, model = "old-model"): Specialist {
  return {
    name,
    baseURL: "https://example.test/v1",
    model,
    enableTools: false,
    paused: false,
  };
}

function team(name: string, members: string[] = []): SpecialistTeam {
  return {
    name,
    members,
  };
}

describe("mergeSpecialist", () => {
  it("adds a newly saved specialist to an existing list", () => {
    const saved = specialist("writer", "new-model");

    expect(mergeSpecialist([specialist("coder")], saved)).toEqual([
      specialist("coder"),
      saved,
    ]);
  });

  it("replaces an existing specialist case-insensitively", () => {
    const saved = specialist(" Writer ", "new-model");

    expect(mergeSpecialist([specialist("writer")], saved)).toEqual([saved]);
  });

  it("does not mutate the cached list", () => {
    const current = [specialist("coder")];

    mergeSpecialist(current, specialist("writer"));

    expect(current).toEqual([specialist("coder")]);
  });
});

describe("specialist and team cache reconciliation", () => {
  it("removes a deleted specialist and its team memberships immediately", () => {
    expect(
      removeSpecialist([specialist("writer"), specialist("coder")], "WRITER"),
    ).toEqual([specialist("coder")]);
    expect(
      removeSpecialistFromTeams(
        [team("content", ["writer", "coder"])],
        "writer",
      ),
    ).toEqual([team("content", ["coder"])]);
  });

  it("reconciles membership after saving a specialist", () => {
    const saved = { ...specialist("writer"), teams: ["content"] };

    expect(
      reconcileTeamMembership(
        [team("content"), team("engineering", ["writer"])],
        saved,
      ),
    ).toEqual([team("content", ["writer"]), team("engineering")]);
  });

  it("reconciles specialist cards after saving or deleting a team", () => {
    const specialists = [
      { ...specialist("writer"), teams: ["old-team"] },
      specialist("coder"),
    ];

    expect(
      reconcileSpecialistTeamMembership(
        specialists,
        team("content", ["writer", "coder"]),
      ),
    ).toEqual([
      { ...specialist("writer"), teams: ["old-team", "content"] },
      { ...specialist("coder"), teams: ["content"] },
    ]);
    expect(removeTeamFromSpecialists(specialists, "old-team")).toEqual([
      { ...specialist("writer"), teams: [] },
      specialist("coder"),
    ]);
  });

  it("removes a deleted team case-insensitively", () => {
    expect(
      removeTeam([team("Content"), team("Engineering")], "content"),
    ).toEqual([team("Engineering")]);
  });

  it("explains when a specialist cannot be deleted", () => {
    expect(specialistDeletionBlockReason(specialist("orchestrator"), [])).toBe(
      "The built-in orchestrator cannot be deleted.",
    );
    expect(
      specialistDeletionBlockReason(specialist("writer"), [
        { ...team("content", ["writer"]), orchestratorName: "writer" },
      ]),
    ).toBe("Reassign or delete team content before deleting its orchestrator.");
    expect(
      specialistDeletionBlockReason(specialist("writer"), []),
    ).toBeUndefined();
  });
});
