import { describe, expect, it, vi } from "vitest";
import { mount, flushPromises } from "@vue/test-utils";
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import ProjectMemoryInspector from "@/components/observability/ProjectMemoryInspector.vue";
import { apiClient } from "@/api/client";
vi.mock("@/api/client", () => ({ apiClient: { get: vi.fn(), post: vi.fn() } }));
describe("project memory inspector", () => {
  it("shows recorded evidence and submits actions against the displayed version", async () => {
    vi.mocked(apiClient.get).mockResolvedValue({
      data: {
        Project: "birch",
        ShadowFeedback: [
          {
            Message: "u",
            Relation: "corrects",
            Model: "fixture",
            QuestionVersion: "project-feedback-v1",
            Prior: "Use amber.",
            Followup: "Try violet instead.",
            Target: "old",
            Candidates: [{ Version: "old", Excerpt: "gate = amber" }],
            Usage: { InputTokens: 300, OutputTokens: 0 },
            DecisionMs: 90,
            QueueMs: 2,
          },
        ],
        Versions: [
          {
            ID: "new",
            Property: "gate",
            Value: "current",
            Origin: "Chat",
            Effective: "2025-01-01",
            Current: true,
          },
        ],
        Answers: [
          {
            ID: "reply",
            Preview: "historical answer",
            Versions: [
              {
                Version: "old",
                Reason: "Previous effective version",
                Excerpt: "gate = historical",
              },
            ],
          },
        ],
      },
    });
    vi.mocked(apiClient.post).mockResolvedValue({ status: 204 });
    const w = mount(ProjectMemoryInspector, {
      props: { session: "reader" },
      global: {
        plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }]],
      },
    });
    try {
      await flushPromises();
      expect(w.text()).toContain("gate = historical");
      expect(w.text()).toContain("Try violet instead.");
      expect(w.text()).toContain("Proposed target");
      expect(w.text()).toContain("Review only");
      expect(w.text()).toContain("Previous effective version");
      for (const label of ["Correct", "Dispute", "Forget"]) {
        await w
          .findAll("button")
          .find((b) => b.text() === label)!
          .trigger("click");
        if (label === "Correct") await w.get("input").setValue("updated");
        await w.get("form").trigger("submit");
        await flushPromises();
        expect(apiClient.post).toHaveBeenLastCalledWith(
          "/debug/memory/project",
          {
            action: label.toLowerCase(),
            value: label === "Correct" ? "updated" : "",
            project: "birch",
            version: "new",
          },
          { params: { session_id: "reader" } },
        );
      }
    } finally {
      w.unmount();
    }
  });
});
