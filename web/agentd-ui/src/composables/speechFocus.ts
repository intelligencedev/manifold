import { watch } from "vue";
import type { useTtsStore } from "@/stores/tts";
import {
  onAssistantStart,
  onAssistantDelta,
  onAssistantFinal,
  onAssistantRollback,
  onAssistantStop,
} from "@/lib/tts/supertonic/speechBus";

type Voice = Pick<
  ReturnType<typeof useTtsStore>,
  | "beginAssistantSpeech"
  | "pushAssistantDelta"
  | "finalizeAssistantSpeech"
  | "rollbackAssistantSpeech"
  | "stopSession"
>;

// Only a new response in the foreground may open playback. Returning to a
// project or conversation must never revive a partially delivered response.
export function connectSpeech(
  voice: Voice,
  session: () => string,
  project: () => string,
) {
  let message: string | undefined;
  function reset() {
    message = undefined;
    voice.stopSession();
  }
  const disconnect = [
    watch([session, project], reset, { flush: "sync" }),
    onAssistantStart((id, next) => {
      if (id !== session()) return;
      message = next;
      voice.beginAssistantSpeech(id, next);
    }),
    onAssistantDelta((id, current, delta) => {
      if (id === session() && current === message)
        voice.pushAssistantDelta(id, current, delta);
    }),
    onAssistantFinal((id, current, text) => {
      if (id !== session() || current !== message) return;
      message = undefined;
      voice.finalizeAssistantSpeech(id, current, text);
    }),
    onAssistantRollback((id, current, chars) => {
      if (id === session() && current === message)
        voice.rollbackAssistantSpeech(id, current, chars);
    }),
    onAssistantStop((id, drain) => {
      if (id && id !== session()) return;
      message = undefined;
      if (!drain) voice.stopSession(id);
    }),
  ];
  return () => {
    for (const off of disconnect) off();
    reset();
  };
}
