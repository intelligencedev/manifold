import { describe, expect, it } from "vitest";
import {
  resolveLeadingChatMention,
  resolveLeadingAgentMention,
  stripLeadingChatMention,
  stripLeadingAgentMention,
} from "@/utils/chatMentions";

describe("resolveLeadingAgentMention", () => {
  it("resolves a leading agent mention and strips it from the prompt", () => {
    expect(
      resolveLeadingAgentMention("@orchestrator-max write a haiku", [
        "orchestrator",
        "orchestrator-max",
      ]),
    ).toEqual({
      agent: "orchestrator-max",
      prompt: "write a haiku",
    });
  });

  it("matches mentions case-insensitively", () => {
    expect(
      resolveLeadingAgentMention("@Orchestrator-Max write a haiku", [
        "orchestrator-max",
      ]),
    ).toEqual({
      agent: "orchestrator-max",
      prompt: "write a haiku",
    });
  });

  it("treats unknown mentions as regular prompt text", () => {
    expect(
      resolveLeadingAgentMention("@unknown write a haiku", ["known"]),
    ).toEqual({
      agent: null,
      prompt: "@unknown write a haiku",
    });
  });
});

describe("stripLeadingAgentMention", () => {
  it("strips punctuation separators after the mention token", () => {
    expect(
      stripLeadingAgentMention(
        "@orchestrator-max: write a haiku",
        "orchestrator-max",
      ),
    ).toBe("write a haiku");
  });
});

describe("resolveLeadingChatMention", () => {
  it("resolves a leading team mention and strips it from the prompt", () => {
    expect(
      resolveLeadingChatMention("@ops write a rollout plan", [
        { kind: "agent", name: "writer" },
        { kind: "team", name: "ops" },
      ]),
    ).toEqual({
      kind: "team",
      name: "ops",
      prompt: "write a rollout plan",
    });
  });

  it("prefers teams when agent and team names collide", () => {
    expect(
      resolveLeadingChatMention("@ops write a rollout plan", [
        { kind: "agent", name: "ops" },
        { kind: "team", name: "ops" },
      ]),
    ).toEqual({
      kind: "team",
      name: "ops",
      prompt: "write a rollout plan",
    });
  });

  it("treats unknown target mentions as regular prompt text", () => {
    expect(
      resolveLeadingChatMention("@unknown write a plan", [
        { kind: "team", name: "ops" },
      ]),
    ).toEqual({
      kind: null,
      name: null,
      prompt: "@unknown write a plan",
    });
  });
});

describe("stripLeadingChatMention", () => {
  it("strips a leading team or agent mention by target name", () => {
    expect(stripLeadingChatMention("@ops: write a plan", "ops")).toBe(
      "write a plan",
    );
  });
});
