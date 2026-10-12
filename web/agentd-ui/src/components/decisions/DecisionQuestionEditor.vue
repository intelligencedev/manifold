<template>
  <article class="rounded-3 border border-border bg-surface p-4">
    <div class="mb-3 flex items-center gap-2">
      <span class="font-mono text-xs text-faint-foreground">{{
        String(index + 1).padStart(2, "0")
      }}</span>
      <label class="sr-only" :for="`${question.id}-name`"
        >Question {{ index + 1 }} name</label
      >
      <input
        :id="`${question.id}-name`"
        :value="question.name"
        class="min-w-0 flex-1 rounded-3 border border-border bg-input px-2 py-1.5 font-mono text-sm"
        placeholder="question_name"
        @input="update({ name: inputValue($event) })"
      />
      <label class="sr-only" :for="`${question.id}-type`"
        >Question {{ index + 1 }} type</label
      >
      <select
        :id="`${question.id}-type`"
        :value="question.type"
        class="rounded-3 border border-border bg-input px-2 py-1.5 text-sm"
        @change="changeType"
      >
        <option value="choice">Choice</option>
        <option value="predicate">Yes / no</option>
        <option value="score">Score</option>
      </select>
      <AppButton
        size="xs"
        variant="ghost"
        :aria-label="`Remove question ${index + 1}`"
        @click="$emit('remove')"
        >×</AppButton
      >
    </div>
    <label
      :for="`${question.id}-instructions`"
      class="mb-1 block text-xs text-muted-foreground"
      >Question / instructions</label
    >
    <textarea
      :id="`${question.id}-instructions`"
      :value="question.instructions"
      rows="2"
      class="w-full resize-y rounded-3 border border-border bg-input px-3 py-2 text-sm"
      placeholder="What should the model decide about this input?"
      @input="update({ instructions: inputValue($event) })"
    />
    <div v-if="question.type !== 'predicate'" class="mt-3 space-y-2">
      <p class="text-xs text-muted-foreground">
        {{
          question.type === "score"
            ? "Ordered levels · lowest to highest"
            : "Options · name and meaning"
        }}
      </p>
      <div v-for="(option, i) in question.options" :key="i" class="flex gap-2">
        <input
          :value="option.value"
          :aria-label="`Question ${index + 1} option ${i + 1} name`"
          class="w-28 rounded-3 border border-border bg-input px-2 py-1.5 text-xs"
          placeholder="Name"
          @input="updateOption(i, 'value', inputValue($event))"
        />
        <input
          :value="option.description"
          :aria-label="`Question ${index + 1} option ${i + 1} description`"
          class="min-w-0 flex-1 rounded-3 border border-border bg-input px-2 py-1.5 text-xs"
          placeholder="Description (optional)"
          @input="updateOption(i, 'description', inputValue($event))"
        />
        <AppButton
          size="xs"
          variant="ghost"
          :aria-label="`Remove option ${i + 1} from question ${index + 1}`"
          :disabled="question.options.length <= 2"
          @click="
            update({ options: question.options.filter((_, j) => j !== i) })
          "
          >×</AppButton
        >
      </div>
      <AppButton
        size="xs"
        variant="ghost"
        :disabled="question.options.length >= 255"
        @click="
          update({
            options: [...question.options, { value: '', description: '' }],
          })
        "
        >+
        {{ question.type === "score" ? "Add level" : "Add option" }}</AppButton
      >
    </div>
    <p v-else class="mt-2 text-xs text-subtle-foreground">
      Returns the probability that the statement is true, from 0 to 1.
    </p>
  </article>
</template>

<script setup lang="ts">
import AppButton from "@/components/ui/AppButton.vue";
import {
  newQuestion,
  type DecisionQuestion,
  type QuestionKind,
} from "@/lib/decisions";

const props = defineProps<{ question: DecisionQuestion; index: number }>();
const emit = defineEmits<{
  update: [question: DecisionQuestion];
  remove: [];
}>();
const inputValue = (event: Event) => (event.target as HTMLInputElement).value;
function update(patch: Partial<DecisionQuestion>) {
  emit("update", { ...props.question, ...patch });
}
function updateOption(
  index: number,
  key: "value" | "description",
  value: string,
) {
  update({
    options: props.question.options.map((option, i) =>
      i === index ? { ...option, [key]: value } : option,
    ),
  });
}
function changeType(event: Event) {
  const type = inputValue(event) as QuestionKind;
  update({
    type,
    options: props.question.options.length
      ? props.question.options
      : newQuestion(type).options,
  });
}
</script>
