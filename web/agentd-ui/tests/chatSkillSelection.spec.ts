import { describe, expect, it, vi } from "vitest";
import { nextTick, ref } from "vue";

import { listSkills } from "@/api/skills";
import { useChatSkillSelection } from "@/composables/chat/useChatSkillSelection";

function jsonResponse(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
  } as Response;
}

const stateSkill = {
  skill_id: "project:warehouse",
  name: "warehouse",
  description: "Long-horizon shelf tracking.",
  source: "project",
  execution_mode: "state",
  state_fields: ["inventory", "processed"],
};

const plainSkill = {
  skill_id: "project:deploy",
  name: "deploy",
  description: "Deploy safely.",
  source: "project",
};

describe("listSkills", () => {
  it("normalizes payload rows and drops entries without an id", async () => {
    const fetchImpl = vi.fn(async () =>
      jsonResponse({ skills: [stateSkill, plainSkill, { name: "orphan" }] }),
    );

    const skills = await listSkills("demo", fetchImpl as never);

    expect(skills).toHaveLength(2);
    expect(skills[0]).toEqual({
      skillId: "project:warehouse",
      name: "warehouse",
      description: "Long-horizon shelf tracking.",
      source: "project",
      executionMode: "state",
      stateFields: ["inventory", "processed"],
    });
    expect(skills[1].executionMode).toBe("");
    expect(skills[1].stateFields).toEqual([]);
  });

  it("skips the request entirely without a project", async () => {
    const fetchImpl = vi.fn();
    expect(await listSkills("  ", fetchImpl as never)).toEqual([]);
    expect(fetchImpl).not.toHaveBeenCalled();
  });

  it("treats a missing project as an empty list, not an error", async () => {
    const fetchImpl = vi.fn(async () => jsonResponse({}, 404));
    expect(await listSkills("gone", fetchImpl as never)).toEqual([]);
  });

  it("throws on an unexpected failure", async () => {
    const fetchImpl = vi.fn(async () => jsonResponse({}, 500));
    await expect(listSkills("demo", fetchImpl as never)).rejects.toThrow();
  });
});

describe("useChatSkillSelection", () => {
  it("offers only state-mode skills", async () => {
    const fetchImpl = vi.fn(async () =>
      jsonResponse({ skills: [stateSkill, plainSkill] }),
    );
    const projectId = ref("demo");
    const selection = useChatSkillSelection(projectId, fetchImpl as never);

    await selection.refresh();

    expect(selection.skills.value).toHaveLength(2);
    expect(selection.stateSkills.value.map((s) => s.skillId)).toEqual([
      "project:warehouse",
    ]);
    expect(selection.available.value).toBe(true);
  });

  it("is unavailable when the project has no state-mode skill", async () => {
    const fetchImpl = vi.fn(async () => jsonResponse({ skills: [plainSkill] }));
    const selection = useChatSkillSelection(ref("demo"), fetchImpl as never);

    await selection.refresh();

    expect(selection.available.value).toBe(false);
  });

  it("clears the selection when the project changes", async () => {
    const fetchImpl = vi.fn(async () => jsonResponse({ skills: [stateSkill] }));
    const projectId = ref("demo");
    const selection = useChatSkillSelection(projectId, fetchImpl as never);

    await selection.refresh();
    selection.setSelectedSkillId("project:warehouse");
    expect(selection.selectedSkillId.value).toBe("project:warehouse");

    projectId.value = "other";
    await nextTick();

    expect(selection.selectedSkillId.value).toBe("");
  });

  // A stale id would be sent and silently ignored by the backend, so the run
  // would look like state mode to the user while executing as a normal chat.
  it("drops a selection that no longer resolves after a refresh", async () => {
    let payload: unknown = { skills: [stateSkill] };
    const fetchImpl = vi.fn(async () => jsonResponse(payload));
    const selection = useChatSkillSelection(ref("demo"), fetchImpl as never);

    await selection.refresh();
    selection.setSelectedSkillId("project:warehouse");

    payload = { skills: [plainSkill] };
    await selection.refresh();

    expect(selection.selectedSkillId.value).toBe("");
  });

  it("reports an error and clears state when the request fails", async () => {
    const fetchImpl = vi.fn(async () => jsonResponse({}, 500));
    const selection = useChatSkillSelection(ref("demo"), fetchImpl as never);

    await selection.refresh();

    expect(selection.error.value).not.toBe("");
    expect(selection.skills.value).toEqual([]);
    expect(selection.loading.value).toBe(false);
  });

  it("clears everything when the project is deselected", async () => {
    const fetchImpl = vi.fn(async () => jsonResponse({ skills: [stateSkill] }));
    const projectId = ref("demo");
    const selection = useChatSkillSelection(projectId, fetchImpl as never);

    await selection.refresh();
    selection.setSelectedSkillId("project:warehouse");

    projectId.value = "";
    await nextTick();
    await selection.refresh();

    expect(selection.skills.value).toEqual([]);
    expect(selection.selectedSkillId.value).toBe("");
  });
});
