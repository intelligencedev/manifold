<template>
  <header
    class="chat-content-column chat-pane-header flex flex-wrap items-center justify-between gap-2 px-4 py-3"
  >
    <div class="min-w-0 flex-1 basis-44">
      <h1
        :title="model.activeSession?.name"
        class="truncate text-base font-semibold text-foreground"
      >
        {{ model.activeSession?.name ?? "Conversation" }}
      </h1>
    </div>
    <div class="flex flex-wrap items-center gap-1">
      <AppButton
        size="xs"
        variant="ghost"
        :aria-expanded="settings"
        @click="settings = !settings"
        >Memory &amp; voice</AppButton
      >
      <slot name="actions" />
    </div>
    <div
      class="flex w-full flex-wrap items-center gap-2 text-xs text-subtle-foreground"
      aria-label="Conversation settings"
    >
      <div class="flex items-center gap-1.5">
        <span class="text-[11px] font-medium text-subtle-foreground">
          Project
        </span>
        <DropdownSelect
          :model-value="model.selectedProjectId"
          :options="model.projectOptions"
          :disabled="model.projectSaving"
          size="xs"
          title="Project for this conversation"
          aria-label="Project"
          class="min-w-[160px]"
          @update:model-value="model.setSelectedProjectId"
        />
      </div>
      <slot name="terminal" />

      <div
        v-show="settings"
        class="flex w-full flex-wrap items-center gap-3 py-1"
        aria-label="Memory controls"
      >
        <label
          class="inline-flex cursor-pointer items-center gap-1.5 text-[11px] font-medium leading-none text-subtle-foreground"
          title="Enable unified evolving, belief, and MAGMA memory for this conversation"
        >
          <input
            type="checkbox"
            class="peer sr-only"
            :checked="model.memoryEnabled"
            :disabled="
              !model.activeSession?.id ||
              model.isStreaming ||
              model.activeMemorySettingsSaving
            "
            aria-label="Memory"
            @change="model.setSessionMemorySetting($event)"
          />
          <span
            class="relative peer-focus-visible:shadow-outline h-4 w-7 rounded-full border transition-colors"
            :class="
              model.memoryEnabled
                ? 'border-accent bg-accent'
                : 'border-border bg-surface'
            "
          >
            <span
              class="absolute top-0.5 h-2.5 w-2.5 rounded-full bg-background shadow-1 transition-transform"
              :class="
                model.memoryEnabled ? 'translate-x-3.5' : 'translate-x-0.5'
              "
            ></span>
          </span>
          <span>Memory</span>
        </label>
        <label
          class="inline-flex cursor-pointer items-center gap-1.5 text-[11px] font-medium leading-none text-subtle-foreground"
          title="Enable Zero-Mem: zero-token retrieval over raw conversation history (no LLM calls for memory operations)"
        >
          <input
            type="checkbox"
            class="peer sr-only"
            :checked="model.zeroMemEnabled"
            :disabled="
              !model.activeSession?.id ||
              model.isStreaming ||
              model.activeMemorySettingsSaving
            "
            aria-label="Zero-Mem"
            @change="model.setSessionZeroMemSetting($event)"
          />
          <span
            class="relative peer-focus-visible:shadow-outline h-4 w-7 rounded-full border transition-colors"
            :class="
              model.zeroMemEnabled
                ? 'border-accent bg-accent'
                : 'border-border bg-surface'
            "
          >
            <span
              class="absolute top-0.5 h-2.5 w-2.5 rounded-full bg-background shadow-1 transition-transform"
              :class="
                model.zeroMemEnabled ? 'translate-x-3.5' : 'translate-x-0.5'
              "
            ></span>
          </span>
          <span>Zero-Mem</span>
        </label>
        <label
          class="inline-flex cursor-pointer items-center gap-1.5 text-[11px] font-medium leading-none text-subtle-foreground"
          :title="model.ttsStatusTitle"
        >
          <input
            type="checkbox"
            class="peer sr-only"
            :checked="model.ttsEnabled"
            :disabled="!model.activeSession?.id"
            aria-label="Text to speech"
            @change="model.setSessionTtsSetting($event)"
          />
          <span
            class="relative peer-focus-visible:shadow-outline h-4 w-7 rounded-full border transition-colors"
            :class="
              model.ttsEnabled
                ? 'border-accent bg-accent'
                : 'border-border bg-surface'
            "
          >
            <span
              class="absolute top-0.5 h-2.5 w-2.5 rounded-full bg-background shadow-1 transition-transform"
              :class="model.ttsEnabled ? 'translate-x-3.5' : 'translate-x-0.5'"
            ></span>
          </span>
          <span>TTS</span>
        </label>
        <span
          v-if="model.ttsEnabled && model.ttsNotice"
          role="status"
          class="text-xs break-words"
          >{{ model.ttsNotice }}</span
        >
      </div>
      <span
        v-if="!settings && model.ttsEnabled && model.ttsNotice"
        role="status"
        >{{ model.ttsNotice }}</span
      >
    </div>
  </header>
</template>

<script setup lang="ts">
import { ref } from "vue";
import AppButton from "@/components/ui/AppButton.vue";
import DropdownSelect from "@/components/DropdownSelect.vue";
import type { ChatHeaderPanelModel } from "@/composables/chat/useChatViewController";

const settings = ref(false);
defineProps<{
  model: ChatHeaderPanelModel;
}>();
</script>
