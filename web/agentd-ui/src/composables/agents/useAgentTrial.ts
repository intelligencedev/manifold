import { computed, onScopeDispose, reactive, ref } from "vue";
import { answerChatInputRequest } from "@/api/chat";
import type { ChatStreamEvent } from "@/api/chatEvents";
import { streamAgentTrial } from "@/api/chatStream";
import type { Agent } from "@/api/client";
import type { RunStep } from "@/api/runs";
import { normalizeInputRequestChoices } from "@/stores/chatInputRequests";
import {
  allowAllSessionChoiceID,
  type ChatInputRequestChoice,
} from "@/types/chat";

export interface TrialTurn {
  id: number;
  question: string;
  answer: string;
  steps: RunStep[];
  state: "running" | "waiting" | "done" | "failed" | "stopped";
  /** Seconds from question to answer. */
  took: number;
  error: string;
  request?: {
    id: string;
    question: string;
    reason: string;
    choices: ChatInputRequestChoice[];
    words: boolean;
  };
}

/** Talks to an agent as it is on the page. Every question starts fresh. */
export function useAgentTrial() {
  const turns = ref<TrialTurn[]>([]);
  const busy = computed(() =>
    turns.value.some(
      (turn) => turn.state === "running" || turn.state === "waiting",
    ),
  );
  let abort: AbortController | undefined;

  function take(turn: TrialTurn, event: ChatStreamEvent, startedAt: number) {
    const seconds = () => (Date.now() - startedAt) / 1000;
    switch (event.type) {
      case "delta":
        turn.answer += event.data;
        break;
      case "delta_rollback":
        turn.answer = turn.answer.slice(
          0,
          Math.max(0, turn.answer.length - event.count),
        );
        break;
      case "final":
        turn.answer = event.data || turn.answer;
        turn.state = "done";
        break;
      case "tool_start":
        turn.steps.push({
          tool: event.tool_name || event.title || "Step",
          title: event.tool_title,
          args: event.args,
          at: seconds(),
          seconds: 0,
        });
        break;
      case "tool_result": {
        const step = turn.steps.at(-1);
        if (step) step.seconds = seconds() - step.at;
        break;
      }
      case "input_request":
        if (!event.request_id || !event.question) return;
        turn.state = "waiting";
        turn.request = {
          id: event.request_id,
          question: event.question,
          reason: event.reason ?? "",
          // The chat ends with the answer, so there is no later to allow.
          choices: normalizeInputRequestChoices(event.choices).filter(
            (choice) => choice.id !== allowAllSessionChoiceID,
          ),
          words: event.allow_free_text === true,
        };
        break;
      case "input_request_cancelled":
        turn.request = undefined;
        break;
      case "error":
        turn.state = "failed";
        turn.error = event.data || event.error || "It stopped with an error.";
    }
  }

  async function ask(question: string, agent: Agent, projectId?: string) {
    if (busy.value) return;
    const startedAt = Date.now();
    const turn: TrialTurn = reactive({
      id: startedAt,
      question,
      answer: "",
      steps: [],
      state: "running",
      took: 0,
      error: "",
    });
    turns.value.push(turn);
    const controller = new AbortController();
    abort = controller;
    try {
      await streamAgentTrial({
        agent,
        question,
        projectId,
        signal: controller.signal,
        onEvent: (event) => take(turn, event, startedAt),
      });
      if (turn.state === "running" || turn.state === "waiting") {
        turn.state = "failed";
        turn.error = "The answer broke off.";
      }
    } catch (error) {
      if (controller.signal.aborted) turn.state = "stopped";
      else {
        turn.state = "failed";
        turn.error ||= error instanceof Error ? error.message : String(error);
      }
    } finally {
      turn.request = undefined;
      turn.took = (Date.now() - startedAt) / 1000;
    }
  }

  async function answer(
    turn: TrialTurn,
    words: string,
    choices: string[] = [],
  ) {
    const request = turn.request;
    if (!request) return;
    try {
      await answerChatInputRequest(request.id, words, choices);
      if (turn.request !== request) return;
      turn.request = undefined;
      turn.state = "running";
      turn.error = "";
    } catch {
      turn.error = "Your answer did not arrive. Try again.";
    }
  }

  const stop = () => abort?.abort();
  const clear = () => {
    stop();
    turns.value = [];
  };
  onScopeDispose(stop);
  return { turns, busy, ask, answer, stop, clear };
}
