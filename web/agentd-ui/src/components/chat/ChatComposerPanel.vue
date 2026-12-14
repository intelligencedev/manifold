<template>
  <footer class="chat-content-column px-4 pb-2 pt-0.5">
    <form
      class="space-y-1.5"
      @dragover.prevent
      @drop.prevent="model.handleDrop"
      @submit.prevent="model.sendCurrentPrompt"
    >
      <div
        v-if="model.chromeOnly"
        class="flex flex-wrap items-center gap-2 px-2 text-xs"
      >
        <span role="status">Next message · Chrome only · Read-only</span>
        <button
          class="underline"
          type="button"
          @click="model.setChromeOnly(false)"
        >
          Remove restriction
        </button>
        <span v-if="model.chromeError" role="alert" class="text-danger">{{
          model.chromeError
        }}</span>
      </div>
      <div v-if="!model.sessionActive" class="flex items-center justify-center gap-3 pb-3">
        <span v-if="model.creationFailed" role="alert" class="text-sm text-danger">
          Could not start a session. Try again.
        </span>
        <button
          class="rounded-md bg-accent px-3 py-1.5 text-sm font-semibold text-accent-foreground"
          type="button"
          :disabled="model.creatingSession"
          @click="model.startSession()"
        >
          {{ model.creatingSession ? "Starting…" : "Start chat" }}
        </button>
      </div>
      <div class="halo-surface chat-prompt-input relative p-1.5">
        <div
          v-if="model.slashMenuOpen"
          class="absolute bottom-full left-3 z-20 mb-1.5 w-80 overflow-hidden rounded-4 border border-border bg-surface ring-1 ring-border/50"
        >
          <div class="max-h-60 overflow-y-auto py-1">
            <button
              v-for="(cand, i) in model.slashCandidates"
              :key="cand.id"
              type="button"
              class="flex w-full items-start justify-between gap-2 px-3 py-2 text-left text-xs transition"
              :class="
                i === model.slashActiveIndex
                  ? 'bg-surface-muted/60 text-foreground'
                  : 'text-subtle-foreground hover:bg-surface-muted/40 hover:text-foreground'
              "
              @mousedown.prevent="model.selectSlashCandidate(cand)"
            >
              <span class="min-w-0">
                <span class="block truncate font-medium">/{{ cand.name }}</span>
                <span class="mt-0.5 block text-[10px] text-faint-foreground">
                  {{ cand.description }}
                </span>
              </span>
              <span class="shrink-0 text-[10px] text-faint-foreground"
                >Command</span
              >
            </button>

            <div
              v-if="!model.slashCandidates.length"
              class="px-3 py-2 text-xs text-faint-foreground"
            >
              No matching commands
            </div>
          </div>
        </div>

        <div
          v-if="model.mentionMenuOpen"
          class="absolute bottom-full left-3 z-20 mb-1.5 w-72 overflow-hidden rounded-4 border border-border bg-surface ring-1 ring-border/50"
        >
          <div class="max-h-60 overflow-y-auto py-1">
            <button
              v-for="(cand, i) in model.mentionCandidates"
              :key="cand.id"
              type="button"
              class="flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-xs transition"
              :class="
                i === model.mentionActiveIndex
                  ? 'bg-surface-muted/60 text-foreground'
                  : 'text-subtle-foreground hover:bg-surface-muted/40 hover:text-foreground'
              "
              @mousedown.prevent="model.selectMentionCandidate(cand)"
            >
              <span class="truncate font-medium">@{{ cand.mentionName }}</span>
              <span class="shrink-0 text-[10px] text-faint-foreground">
                {{
                  cand.kind === "team_orchestrator"
                    ? "Team orchestrator"
                    : cand.model
                      ? `Model ${cand.model}`
                      : ""
                }}
              </span>
            </button>

            <div
              v-if="!model.mentionCandidates.length"
              class="px-3 py-2 text-xs text-faint-foreground"
            >
              No matching participants
            </div>
          </div>
        </div>

        <div class="flex items-center gap-2">
          <div class="relative min-w-0 flex-1 px-1.5">
            <div
              v-if="!model.draft"
              class="pointer-events-none absolute inset-y-0 left-1.5 right-1.5 flex items-center text-sm leading-5"
              aria-hidden="true"
            >
              <span class="truncate">
                <span class="text-faint-foreground">{{
                  model.composerPlaceholder
                }}</span>
                <span
                  v-if="
                    model.commandPolicyAllowAllActive &&
                    model.sessionActive &&
                    !model.hasPendingInputRequest
                  "
                  class="text-warning/70"
                  >&nbsp;WARNING: All commands allowed.</span
                >
              </span>
            </div>
            <textarea
              :ref="model.setComposerRef"
              :value="model.draft"
              rows="1"
              aria-label="Message"
              class="w-full min-w-0 resize-none bg-transparent py-1 text-sm leading-5 text-foreground outline-none placeholder:text-transparent"
              :placeholder="model.composerPlaceholder"
              :disabled="!model.sessionActive || model.hasPendingInputRequest"
              @keydown="model.handleComposerKeydown"
              @input="
                model.handleComposerInput(
                  ($event.target as HTMLTextAreaElement | null)?.value || '',
                )
              "
              @keyup="model.handleComposerKeyup"
              @click="
                model.updateMentionState();
                model.updateSlashState();
              "
            ></textarea>
          </div>

          <div class="flex shrink-0 items-center gap-0.5">
            <input
              :ref="model.setFileInputRef"
              type="file"
              multiple
              class="hidden"
              accept="image/png,image/jpeg,text/plain,text/markdown,text/*"
              @change="model.handleFileInputChange"
            />

            <button
              type="button"
              class="inline-flex h-7 w-7 items-center justify-center rounded-3 transition focus-visible:shadow-outline"
              title="Attach files"
              aria-label="Attach files"
              :disabled="!model.sessionActive || model.hasPendingInputRequest"
              :class="
                !model.sessionActive || model.hasPendingInputRequest
                  ? 'cursor-not-allowed text-foreground/40 opacity-50'
                  : 'text-foreground/70 hover:text-accent'
              "
              @click="
                model.sessionActive && !model.hasPendingInputRequest
                  ? model.triggerFilePicker()
                  : undefined
              "
            >
              <SolarPaperclip2Bold class="h-4 w-4" />
            </button>

            <button
              type="button"
              class="inline-flex h-7 w-7 items-center justify-center rounded-3 transition focus-visible:shadow-outline"
              :class="[
                model.isRecording
                  ? 'text-danger hover:text-danger/90'
                  : 'text-foreground/70 hover:text-accent',
                model.isStreaming ||
                !model.canUseMic ||
                !model.sessionActive ||
                model.hasPendingInputRequest
                  ? 'cursor-not-allowed opacity-50'
                  : '',
              ]"
              :disabled="
                model.isStreaming ||
                !model.canUseMic ||
                !model.sessionActive ||
                model.hasPendingInputRequest
              "
              :title="
                model.isRecording ? 'Stop recording' : 'Record voice prompt'
              "
              :aria-label="
                model.isRecording ? 'Stop recording' : 'Record voice prompt'
              "
              @click="
                model.isRecording
                  ? model.stopRecording()
                  : model.startRecording()
              "
            >
              <SolarMicrophone3Bold class="h-4 w-4" />
            </button>

            <button
              type="button"
              class="inline-flex h-7 w-7 items-center justify-center rounded-3 transition focus-visible:shadow-outline"
              :class="[
                model.commandPolicyAllowAllActive
                  ? 'bg-warning/20 text-warning hover:bg-warning/30'
                  : 'text-foreground/70 hover:text-accent',
                !model.sessionActive ||
                model.hasPendingInputRequest ||
                model.commandPolicyDisablePending
                  ? 'cursor-not-allowed opacity-50'
                  : '',
              ]"
              :disabled="
                !model.sessionActive ||
                model.hasPendingInputRequest ||
                model.commandPolicyDisablePending
              "
              :title="
                model.commandPolicyAllowAllActive
                  ? 'All commands allowed for this session — click to disable'
                  : 'Allow all commands for this session'
              "
              :aria-label="
                model.commandPolicyAllowAllActive
                  ? 'All commands allowed for this session — click to disable'
                  : 'Allow all commands for this session'
              "
              :aria-pressed="model.commandPolicyAllowAllActive"
              @click="
                model.commandPolicyAllowAllActive
                  ? model.disableSessionCommandPolicyAllowAll()
                  : model.openCommandPolicyAllowAllDialog()
              "
            >
              <UnlockedBold
                v-if="model.commandPolicyAllowAllActive"
                class="h-4 w-4"
              />
              <LockedBold v-else class="h-4 w-4" />
            </button>

            <label
              v-if="model.skillPickerAvailable"
              class="inline-flex items-center gap-1 text-[11px] text-foreground/70"
              :title="
                model.selectedSkill
                  ? `Runs ${model.selectedSkill.name} with an explicit execution state instead of a conversation history` +
                    (model.selectedSkill.stateFields.length
                      ? ` (tracks: ${model.selectedSkill.stateFields.join(', ')})`
                      : '')
                  : 'Run a skill that keeps an explicit execution state instead of a conversation history'
              "
            >
              <span class="sr-only">Skill</span>
              <select
                class="h-7 max-w-[11rem] rounded-3 border border-border bg-surface px-1.5 text-[11px] text-foreground focus-visible:shadow-outline"
                :class="
                  model.isStreaming || model.hasPendingInputRequest
                    ? 'cursor-not-allowed opacity-50'
                    : ''
                "
                :disabled="model.isStreaming || model.hasPendingInputRequest"
                :value="model.selectedSkillId"
                @change="
                  model.setSelectedSkillId(
                    ($event.target as HTMLSelectElement).value,
                  )
                "
              >
                <option value="">No skill</option>
                <option
                  v-for="skill in model.skillOptions"
                  :key="skill.skillId"
                  :value="skill.skillId"
                >
                  {{ skill.name }}
                </option>
              </select>
            </label>

            <button
              type="button"
              class="inline-flex h-7 w-7 items-center justify-center rounded-3 transition focus-visible:shadow-outline"
              :class="[
                model.imagePrompt
                  ? 'bg-accent/20 text-accent hover:bg-accent/30'
                  : 'text-foreground/70 hover:text-accent',
                model.isStreaming ||
                !model.sessionActive ||
                model.hasPendingInputRequest
                  ? 'cursor-not-allowed opacity-50'
                  : '',
              ]"
              :disabled="
                model.isStreaming ||
                !model.sessionActive ||
                model.hasPendingInputRequest
              "
              title="Generate image response"
              aria-label="Generate image response"
              @click="model.setImagePromptValue(!model.imagePrompt)"
            >
              <Camera class="h-4 w-4" />
            </button>

            <button
              type="button"
              class="inline-flex h-7 w-7 items-center justify-center rounded-3 transition focus-visible:shadow-outline"
              :class="[
                model.isStreaming
                  ? 'border border-danger/60 text-foreground/80 hover:text-danger'
                  : 'bg-accent text-accent-foreground hover:bg-accent/90',
              ]"
              :title="
                model.isStreaming &&
                !model.hasPendingInputRequest &&
                (model.draft.trim() || model.pendingAttachments.length)
                  ? 'Send message'
                  : model.isStreaming
                    ? 'Stop generating'
                    : 'Send message'
              "
              :aria-label="
                model.isStreaming &&
                !model.hasPendingInputRequest &&
                (model.draft.trim() || model.pendingAttachments.length)
                  ? 'Send message'
                  : model.isStreaming
                    ? 'Stop generating'
                    : 'Send message'
              "
              :disabled="
                !model.isStreaming &&
                (!model.sessionActive ||
                  (!model.draft.trim() && !model.pendingAttachments.length))
              "
              @click="
                model.isStreaming &&
                !model.hasPendingInputRequest &&
                (model.draft.trim() || model.pendingAttachments.length)
                  ? model.sendCurrentPrompt()
                  : model.isStreaming
                    ? model.stopStreaming()
                    : model.sendCurrentPrompt()
              "
            >
              <SolarStopBold v-if="model.isStreaming" class="h-3.5 w-3.5" />
              <SolarArrowToTopLeftBold v-else class="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      </div>
      <p
        v-if="model.commandPolicyDisableError"
        class="px-1 text-[11px] text-danger"
      >
        {{ model.commandPolicyDisableError }}
      </p>
      <p v-if="model.attachmentError" class="px-1 text-[11px] text-danger">
        {{ model.attachmentError }}
      </p>
      <p v-if="model.slashCommandError" class="px-1 text-[11px] text-danger">
        {{ model.slashCommandError }}
      </p>
      <p
        v-if="model.slashCommandStatus && !model.slashCommandError"
        class="px-1 text-[11px] text-subtle-foreground"
      >
        {{ model.slashCommandStatus }}
      </p>
      <p v-if="model.transcriptionError" class="px-1 text-[11px] text-danger">
        {{ model.transcriptionError }}
      </p>
      <div v-if="model.pendingAttachments.length" class="space-y-2">
        <div
          v-if="model.imageAttachments.length"
          class="flex gap-2 overflow-x-auto pb-1"
        >
          <div
            v-for="img in model.imageAttachments"
            :key="img.id"
            class="relative shrink-0"
          >
            <img
              :src="img.previewUrl"
              :alt="img.name"
              class="h-14 w-14 rounded border border-border object-cover"
            />
            <button
              type="button"
              class="absolute -right-1 -top-1 rounded-full bg-surface px-1 text-[10px] shadow ring-1 ring-border hover:text-danger"
              @click="model.removeAttachment(img.id)"
            >
              ×
            </button>
          </div>
        </div>
        <div v-if="model.textAttachments.length" class="flex flex-wrap gap-2">
          <span
            v-for="t in model.textAttachments"
            :key="t.id"
            class="inline-flex items-center gap-1 rounded-full border border-border bg-surface px-2 py-1 text-[11px]"
          >
            <span class="max-w-[180px] truncate">{{ t.name }}</span>
            <button
              type="button"
              class="text-faint-foreground hover:text-danger"
              @click="model.removeAttachment(t.id)"
            >
              ×
            </button>
          </span>
        </div>
      </div>
    </form>
  </footer>
</template>

<script setup lang="ts">
import LockedBold from "@/components/icons/LockedBold.vue";
import UnlockedBold from "@/components/icons/UnlockedBold.vue";
import SolarArrowToTopLeftBold from "@/components/icons/SolarArrowToTopLeftBold.vue";
import Camera from "@/components/icons/Camera.vue";
import SolarMicrophone3Bold from "@/components/icons/SolarMicrophone3Bold.vue";
import SolarPaperclip2Bold from "@/components/icons/SolarPaperclip2Bold.vue";
import SolarStopBold from "@/components/icons/SolarStopBold.vue";
import type { ChatComposerPanelModel } from "@/composables/chat/useChatViewController";

defineProps<{
  model: ChatComposerPanelModel;
}>();
</script>
