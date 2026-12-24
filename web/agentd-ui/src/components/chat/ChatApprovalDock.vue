<template>
  <Transition name="approval-dock">
    <section
      v-if="current"
      class="chat-content-column approval-dock"
      role="alertdialog"
      aria-live="assertive"
      :aria-label="`Approval required: ${current.request.question}`"
    >
      <header class="approval-dock-header">
        <span class="approval-dock-dot" aria-hidden="true"></span>
        <span class="approval-dock-kicker">Approval required</span>
        <span v-if="queueLabel" class="approval-dock-queue">
          {{ queueLabel }}
        </span>
        <span class="approval-dock-agent">
          {{ current.request.agent || model.agentNameFor(current.message) }}
        </span>
      </header>

      <p class="approval-dock-question">{{ current.request.question }}</p>
      <p v-if="current.request.reason" class="approval-dock-reason">
        {{ current.request.reason }}
      </p>

      <form class="approval-dock-form" @submit.prevent="submit">
        <div
          v-if="current.request.choices.length"
          class="approval-dock-choices"
          role="radiogroup"
        >
          <label
            v-for="(choice, index) in current.request.choices"
            :key="choice.id"
            class="approval-dock-choice"
            :class="{
              'approval-dock-choice--selected': isSelected(choice.id),
              'approval-dock-choice--danger': isDangerousChoice(choice.id),
            }"
          >
            <input
              :type="current.request.multiple ? 'checkbox' : 'radio'"
              :name="
                model.inputRequestFieldName(current.message, current.request)
              "
              :checked="isSelected(choice.id)"
              :disabled="submitting"
              @change="toggle(choice.id)"
            />
            <span class="min-w-0">
              <span class="approval-dock-choice-label">
                <kbd class="approval-dock-key">{{ index + 1 }}</kbd>
                {{ choice.label }}
              </span>
              <span
                v-if="choice.description"
                class="approval-dock-choice-description"
              >
                {{ choice.description }}
              </span>
            </span>
          </label>
        </div>

        <textarea
          v-if="current.request.allowFreeText"
          :value="model.inputRequestDraft(current.message, current.request)"
          class="approval-dock-textarea"
          rows="2"
          placeholder="Optional instructions for the model..."
          :disabled="submitting"
          @input="
            model.setInputRequestDraft(
              current.message,
              current.request,
              ($event.target as HTMLTextAreaElement | null)?.value || '',
            )
          "
        ></textarea>

        <p v-if="errorText" class="approval-dock-error">{{ errorText }}</p>

        <div class="approval-dock-actions">
          <span class="approval-dock-hint">
            Press <kbd class="approval-dock-key">1</kbd>–<kbd
              class="approval-dock-key"
              >{{ current.request.choices.length || 1 }}</kbd
            >
            to choose, <kbd class="approval-dock-key">Enter</kbd> to submit
          </span>
          <button
            type="submit"
            class="approval-dock-submit"
            :disabled="!canSubmit || submitting"
          >
            {{ submitting ? "Submitting..." : "Continue" }}
          </button>
        </div>
      </form>
    </section>
  </Transition>
</template>

<script setup lang="ts">
import { computed, watch, onBeforeUnmount, onMounted } from "vue";
import type { ChatTranscriptModel } from "@/composables/chat/useChatViewController";
import {
  allowAllSessionChoiceID,
  type ChatInputRequest,
  type ChatMessage,
} from "@/types/chat";

const props = defineProps<{
  pending: { message: ChatMessage; request: ChatInputRequest }[];
  model: ChatTranscriptModel;
}>();

const current = computed(() => props.pending[0]);

let shownAt = 0;
watch(() => current.value?.request.id, () => {
  shownAt = Date.now();
}, { immediate: true, flush: "sync" });

const queueLabel = computed(() =>
  props.pending.length > 1 ? `1 of ${props.pending.length}` : "",
);

const submitting = computed(() =>
  current.value
    ? props.model.isInputRequestSubmitting(
        current.value.message,
        current.value.request,
      )
    : false,
);

const canSubmit = computed(() =>
  current.value
    ? props.model.canSubmitInputRequest(
        current.value.message,
        current.value.request,
      )
    : false,
);

const errorText = computed(() => {
  if (!current.value) return "";
  return (
    props.model.inputRequestLocalError(
      current.value.message,
      current.value.request,
    ) ||
    current.value.request.error ||
    ""
  );
});

// "Allow all in this session" stops the model from asking again for the rest
// of the session, not just this command, so it reads as routine next to
// "Approve once" unless it's visually called out.
function isDangerousChoice(choiceId: string) {
  return choiceId === allowAllSessionChoiceID;
}

function isSelected(choiceId: string) {
  if (!current.value) return false;
  return props.model.inputRequestChoiceSelected(
    current.value.message,
    current.value.request,
    choiceId,
  );
}

function toggle(choiceId: string) {
  if (!current.value) return;
  props.model.toggleInputRequestChoice(
    current.value.message,
    current.value.request,
    choiceId,
  );
}

function submit() {
  if (!current.value || !canSubmit.value || submitting.value) return;
  void props.model.submitInputRequest(
    current.value.message,
    current.value.request,
  );
}

function isEditable(target: HTMLElement | null) {
  if (!target) return false;
  const tag = target.tagName;
  return (
    tag === "INPUT" ||
    tag === "TEXTAREA" ||
    tag === "SELECT" ||
    target.isContentEditable
  );
}

// Number keys pick a choice, Enter submits. Escape is deliberately not bound to
// deny -- declining a command should never be a stray keystroke. Shortcuts stay
// out of the way while the user is typing anywhere, including this card's own
// free-text box, where only Cmd/Ctrl+Enter submits.
function handleKeydown(event: KeyboardEvent) {
  if (!current.value || submitting.value) return;
  if (event.repeat || event.isComposing || Date.now() - shownAt < 700) return;
  const target = event.target as HTMLElement | null;
  const editing = isEditable(target);
  const inOwnTextarea = Boolean(
    target?.classList?.contains("approval-dock-textarea"),
  );

  if (event.key === "Enter") {
    const submitChord = inOwnTextarea && (event.metaKey || event.ctrlKey);
    if (editing && !submitChord) return;
    if (!canSubmit.value) return;
    event.preventDefault();
    submit();
    return;
  }
  if (editing || event.metaKey || event.ctrlKey || event.altKey) return;
  const index = Number(event.key) - 1;
  const choice = current.value.request.choices[index];
  if (!Number.isInteger(index) || index < 0 || !choice) return;
  event.preventDefault();
  toggle(choice.id);
}

onMounted(() => window.addEventListener("keydown", handleKeydown));
onBeforeUnmount(() => window.removeEventListener("keydown", handleKeydown));
</script>
