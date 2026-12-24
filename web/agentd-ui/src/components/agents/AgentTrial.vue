<script setup lang="ts">
import { ref } from "vue";
import type { Agent } from "@/api/client";
import { useAgentTrial } from "@/composables/agents/useAgentTrial";
import AppButton from "@/components/ui/AppButton.vue";
import RichMarkdown from "@/components/chat/RichMarkdown.vue";
const props = defineProps<{ build: () => Agent }>();
const { turns, busy, stop, ask, answer, clear } = useAgentTrial();
const question = ref("");
const reply = ref("");
const submitting = ref(false);
function run() {
  if (!question.value.trim() || busy.value) return;
  void ask(question.value.trim(), props.build());
  question.value = "";
  reply.value = "";
}
async function respond(text: string, choices: string[]) {
  const turn = turns.value.at(-1);
  if (!turn?.request || submitting.value) return;
  submitting.value = true;
  try {
    await answer(turn, text, choices);
    reply.value = "";
  } finally {
    submitting.value = false;
  }
}
</script>
<template>
  <section
    class="mb-4 shrink-0 space-y-3 rounded-lg border border-border bg-surface p-4 text-sm"
    aria-label="Test agent"
  >
    <p class="text-xs text-muted-foreground">
      Each test uses the current draft and starts without chat history or
      memory. Enabled tools can make real changes.
    </p>
    <article
      v-for="turn in turns"
      :key="turn.id"
      class="space-y-2 border-t border-border pt-2"
    >
      <strong>{{ turn.question }}</strong> · {{ turn.state }}
      <p v-for="(step, i) in turn.steps" :key="i" class="text-xs">
        {{ step.title || step.tool }}
      </p>
      <div
        v-if="turn.answer"
        class="max-h-72 overflow-auto break-words"
      >
        <RichMarkdown
          :source="turn.answer"
          :streaming="turn.state === 'running'"
        />
      </div>
      <p v-if="turn.error" role="alert" class="text-danger">{{ turn.error }}</p>
      <fieldset
        v-if="turn.request"
        :key="turn.request.id"
        :disabled="submitting"
        class="space-y-2"
      >
        <legend>{{ turn.request.question }}</legend>
        <p>{{ turn.request.reason }}</p>
        <AppButton
          v-for="choice in turn.request.choices"
          :key="choice.id"
          size="sm"
          :title="choice.description"
          @click="respond('', [choice.id])"
          >{{ choice.label }}</AppButton
        >
        <template v-if="turn.request.words">
          <input
            v-model="reply"
            aria-label="Answer"
            class="rounded border border-border bg-surface p-2"
          />
          <AppButton
            size="sm"
            :disabled="!reply.trim()"
            @click="respond(reply, [])"
            >Answer</AppButton
          >
        </template>
      </fieldset>
    </article>
    <form class="flex gap-2" @submit.prevent="run">
      <textarea
        v-model="question"
        rows="2"
        placeholder="Ask the draft agent…"
        aria-label="Test question"
        class="min-w-0 flex-1 rounded border border-border bg-surface p-2"
      />
      <AppButton v-if="busy" type="button" @click="stop">Stop</AppButton>
      <AppButton v-else type="submit" :disabled="!question.trim()"
        >Run test</AppButton
      >
      <AppButton v-if="turns.length && !busy" type="button" @click="clear"
        >Clear</AppButton
      >
    </form>
  </section>
</template>
