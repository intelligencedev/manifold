import { describe, expect, it } from "vitest";
import {
  appendSkillStateStep,
  previousStateFor,
  skillStateStepFromEvent,
  summarizePatch,
} from "@/stores/chatSkillState";
import { createChatStoreState } from "@/stores/chatStoreState";
import { handleStreamEvent } from "@/stores/chatStreamEvents";
import type { ChatSkillStateStep } from "@/types/chat";

const sessionId = "session-1";
const assistantId = "assistant-1";
const streamId = "stream-1";

function makeState() {
  const state = createChatStoreState();
  state.setStreamingState(sessionId, {
    streamId,
    runId: "run-1",
    controller: undefined,
  } as never);
  state.setMessages(sessionId, [
    {
      id: assistantId,
      role: "assistant",
      content: "",
      createdAt: "2026-08-29T00:00:00.000Z",
      streaming: true,
    },
  ]);
  return state;
}

function feed(state: ReturnType<typeof createChatStoreState>, event: object) {
  handleStreamEvent(
    state,
    { invalidateQueries: () => undefined },
    event as never,
    sessionId,
    assistantId,
    streamId,
  );
}

function messageSteps(
  state: ReturnType<typeof createChatStoreState>,
): ChatSkillStateStep[] {
  return state.messagesBySession.value[sessionId][0].skillState ?? [];
}

describe("skill_state stream events", () => {
  it("accumulates one entry per transition", () => {
    const state = makeState();

    feed(state, {
      type: "skill_state",
      step: 0,
      version: 1,
      state: { inventory: { s1: "box" } },
      patch: { inventory: { s1: "box" } },
      action: "shelf_op",
      attempts: 1,
    });
    feed(state, {
      type: "skill_state",
      step: 1,
      version: 2,
      state: { inventory: { s1: "box", s2: "crate" } },
      patch: { inventory: { s2: "crate" } },
      action: "shelf_op",
    });

    const steps = messageSteps(state);
    expect(steps).toHaveLength(2);
    expect(steps[1].version).toBe(2);
    expect(steps[1].state).toEqual({ inventory: { s1: "box", s2: "crate" } });
  });

  it("replaces a step that is re-emitted when a run resumes", () => {
    const state = makeState();

    feed(state, {
      type: "skill_state",
      step: 0,
      version: 1,
      state: { a: 1 },
      patch: { a: 1 },
    });
    feed(state, {
      type: "skill_state",
      step: 0,
      version: 1,
      state: { a: 2 },
      patch: { a: 2 },
    });

    const steps = messageSteps(state);
    expect(steps).toHaveLength(1);
    expect(steps[0].state).toEqual({ a: 2 });
  });

  it("ignores a malformed event", () => {
    const state = makeState();
    feed(state, { type: "skill_state", state: { a: 1 } });
    expect(messageSteps(state)).toHaveLength(0);
  });
});

describe("skillStateStepFromEvent", () => {
  it("decodes diagnostics and drops entries without a code", () => {
    const step = skillStateStepFromEvent({
      type: "skill_state",
      step: 2,
      version: 3,
      state: {},
      patch: {},
      done: true,
      attempts: 2,
      diagnostics: [
        {
          severity: "warning",
          code: "full_state_resend",
          message: "resend",
          path: "state_patch",
        },
        { severity: "error", message: "no code so it is dropped" },
      ],
    } as never);

    expect(step).not.toBeNull();
    expect(step?.done).toBe(true);
    expect(step?.attempts).toBe(2);
    expect(step?.diagnostics).toEqual([
      {
        severity: "warning",
        code: "full_state_resend",
        message: "resend",
        path: "state_patch",
      },
    ]);
  });

  it("coerces non-object state and patch to empty objects", () => {
    const step = skillStateStepFromEvent({
      type: "skill_state",
      step: 0,
      state: "not an object",
      patch: ["also", "not"],
    } as never);

    expect(step?.state).toEqual({});
    expect(step?.patch).toEqual({});
    expect(step?.version).toBe(0);
  });
});

describe("summarizePatch", () => {
  it("classifies keys by merge semantics", () => {
    const changes = summarizePatch(
      { added: 1, changed: 2, removed: null },
      { changed: 1, removed: "gone", kept: true },
    );

    expect(changes).toEqual([
      { key: "added", kind: "added", value: 1 },
      { key: "changed", kind: "changed", value: 2 },
      { key: "removed", kind: "removed" },
    ]);
  });

  it("reports an empty patch as no changes", () => {
    expect(summarizePatch({}, { a: 1 })).toEqual([]);
  });
});

describe("previousStateFor", () => {
  it("uses the prior step's state, and an empty state at step zero", () => {
    const steps = [
      { step: 0, version: 1, state: { a: 1 }, patch: { a: 1 } },
      { step: 1, version: 2, state: { a: 1, b: 2 }, patch: { b: 2 } },
    ] as ChatSkillStateStep[];

    expect(previousStateFor(steps, 0)).toEqual({});
    expect(previousStateFor(steps, 1)).toEqual({ a: 1 });
  });
});

describe("appendSkillStateStep", () => {
  it("keeps steps ordered even when they arrive out of order", () => {
    let steps: ChatSkillStateStep[] | undefined;
    for (const index of [2, 0, 1]) {
      steps = appendSkillStateStep(steps, {
        step: index,
        version: index + 1,
        state: {},
        patch: {},
      });
    }
    expect(steps?.map((entry) => entry.step)).toEqual([0, 1, 2]);
  });
});
