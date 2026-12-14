import { ref } from "vue";
import { expect, it, vi } from "vitest";
import { connectSpeech } from "@/composables/speechFocus";
import {
  emitAssistantStart,
  emitAssistantDelta,
  emitAssistantRollback,
  emitAssistantFinal,
  emitAssistantStop,
} from "@/lib/tts/supertonic/speechBus";

it("never resumes old speech on returning to a session or project", () => {
  const session = ref("a");
  const project = ref("p");
  const voice = {
    beginAssistantSpeech: vi.fn(),
    stopSession: vi.fn(),
    pushAssistantDelta: vi.fn(),
    rollbackAssistantSpeech: vi.fn(),
    finalizeAssistantSpeech: vi.fn(),
  };
  const close = connectSpeech(
    voice,
    () => session.value,
    () => project.value,
  );
  try {
    emitAssistantStart("a", "1");
    emitAssistantDelta("a", "1", "one");
    emitAssistantStart("b", "2");
    emitAssistantDelta("b", "2", "two");
    emitAssistantRollback("a", "1", 2);
    expect(voice.rollbackAssistantSpeech).toHaveBeenCalledWith("a", "1", 2);
    session.value = "b";
    session.value = "a";
    emitAssistantDelta("a", "1", "stale");
    emitAssistantStart("a", "3");
    project.value = "q";
    emitAssistantFinal("a", "3", "stale");
    expect(voice.stopSession).toHaveBeenCalledTimes(3);
    emitAssistantStart("a", "4");
    emitAssistantStop("a", true);
    emitAssistantFinal("a", "4", "stopped");
    expect(voice.stopSession).toHaveBeenCalledTimes(3);
    emitAssistantStart("a", "5");
    emitAssistantFinal("a", "5", "final");
    emitAssistantFinal("a", "5", "duplicate");
    expect(voice.pushAssistantDelta).toHaveBeenCalledExactlyOnceWith(
      "a",
      "1",
      "one",
    );
    expect(voice.finalizeAssistantSpeech).toHaveBeenCalledExactlyOnceWith(
      "a",
      "5",
      "final",
    );
  } finally {
    close();
  }
  emitAssistantStart("a", "6");
  expect(voice.beginAssistantSpeech).toHaveBeenCalledTimes(4);
});
