<template>
  <section class="realtime-view native-view h-full min-h-0 overflow-y-auto">
    <div
      class="mx-auto flex h-full min-h-[580px] max-w-[1500px] flex-col gap-3"
    >
      <header class="workspace-toolbar shrink-0">
        <div class="flex min-w-0 items-center gap-2.5">
          <h1 class="text-base font-semibold text-foreground">Realtime voice</h1>
          <span
            class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-medium"
            :class="statusPillClasses"
          >
            <span
              class="h-1.5 w-1.5 rounded-full"
              :class="statusDotClasses"
              aria-hidden="true"
            ></span>
            {{ realtime.callActive.value ? realtime.statusLabel.value : "Standby" }}
          </span>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <AppButton
            v-if="realtime.isNativeMode.value"
            size="sm"
            :pressed="modelParamsOpen"
            :aria-expanded="modelParamsOpen"
            @click="modelParamsOpen = !modelParamsOpen"
            >Model setup</AppButton
          >
          <AppButton
            size="sm"
            :pressed="audioOpen"
            :aria-expanded="audioOpen"
            @click="audioOpen = !audioOpen"
            >Audio setup</AppButton
          >
          <AppButton
            size="sm"
            :pressed="transcriptOpen"
            :aria-expanded="transcriptOpen"
            @click="transcriptOpen = !transcriptOpen"
            >Transcript</AppButton
          >
        </div>
      </header>

      <section
        aria-label="Voice session"
        class="grid shrink-0 gap-3 px-1 sm:grid-cols-3"
      >
        <div class="flex min-w-0 flex-col gap-1.5">
          <label
            for="realtime-conversation"
            class="text-xs font-medium text-subtle-foreground"
          >
            Conversation
          </label>
          <div class="flex items-center gap-2">
            <div class="relative min-w-0 flex-1">
              <select
                id="realtime-conversation"
                class="realtime-select halo-focus h-9 w-full min-w-0 appearance-none truncate rounded-md border border-border bg-input pl-3 pr-8 text-sm text-foreground disabled:cursor-not-allowed disabled:opacity-60"
                :value="realtime.activeSessionId.value"
                :disabled="realtime.callActive.value"
                @change="selectConversation"
              >
                <option value="" disabled>Select a conversation</option>
                <option
                  v-for="session in realtime.sessions.value"
                  :key="session.id"
                  :value="session.id"
                >
                  {{ session.name }}
                </option>
              </select>
              <svg
                class="pointer-events-none absolute right-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-subtle-foreground"
                viewBox="0 0 16 16"
                fill="none"
                stroke="currentColor"
                stroke-width="1.5"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path d="M5 6.5 8 9.5 11 6.5" />
              </svg>
            </div>
            <AppButton
              size="sm"
              variant="neutral"
              class="h-9 shrink-0"
              :disabled="realtime.callActive.value"
              aria-label="Create realtime conversation"
              title="Create realtime conversation"
              @click="realtime.createNewConversation"
            >
              New
            </AppButton>
          </div>
        </div>

        <div class="flex min-w-0 flex-col gap-1.5">
          <div class="flex items-center justify-between gap-2">
            <label
              for="realtime-engine"
              class="text-xs font-medium text-subtle-foreground"
            >
              Engine
            </label>
            <RouterLink
              :to="{ name: 'settings', query: { section: 'realtime' } }"
              class="text-[11px] font-medium text-accent hover:underline"
            >
              Configure…
            </RouterLink>
          </div>
          <div class="relative min-w-0">
            <select
              id="realtime-engine"
              class="realtime-select halo-focus h-9 w-full min-w-0 appearance-none truncate rounded-md border border-border bg-input pl-3 pr-8 text-sm text-foreground disabled:cursor-not-allowed disabled:opacity-60"
              :value="realtime.selectedEngine.value"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              @change="selectEngine"
            >
              <option value="cascaded">Cascaded (STT + Agent + TTS)</option>
              <optgroup
                v-if="realtime.nativeProfiles.value.length"
                label="Full-duplex multimodal"
              >
                <option
                  v-for="profile in realtime.nativeProfiles.value"
                  :key="profile.id"
                  :value="`profile:${profile.id}`"
                >
                  {{ profile.name }}
                </option>
              </optgroup>
            </select>
            <svg
              class="pointer-events-none absolute right-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-subtle-foreground"
              viewBox="0 0 16 16"
              fill="none"
              stroke="currentColor"
              stroke-width="1.5"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <path d="M5 6.5 8 9.5 11 6.5" />
            </svg>
          </div>
        </div>

        <div
          v-if="!realtime.isNativeMode.value"
          class="flex min-w-0 flex-col gap-1.5"
        >
          <label
            for="realtime-responder"
            class="text-xs font-medium text-subtle-foreground"
          >
            Responder
          </label>
          <div class="relative min-w-0">
            <select
              id="realtime-responder"
              class="realtime-select halo-focus h-9 w-full min-w-0 appearance-none truncate rounded-md border border-border bg-input pl-3 pr-8 text-sm text-foreground disabled:cursor-not-allowed disabled:opacity-60"
              :value="realtime.selectedResponder.value"
              :disabled="
                !realtime.activeSessionId.value ||
                realtime.callActive.value ||
                realtime.connecting.value ||
                realtime.respondersLoading.value ||
                realtime.responderUpdating.value
              "
              @change="selectResponder"
            >
              <option value="agent:orchestrator">Main orchestrator</option>
              <optgroup
                v-if="realtime.availableTeams.value.length"
                label="Teams"
              >
                <option
                  v-for="team in realtime.availableTeams.value"
                  :key="`team:${team.name}`"
                  :value="`team:${team.name}`"
                >
                  {{ team.name }} (team)
                </option>
              </optgroup>
              <optgroup
                v-if="realtime.availableAgents.value.length"
                label="Agents"
              >
                <option
                  v-for="agent in realtime.availableAgents.value"
                  :key="`agent:${agent.name}`"
                  :value="`agent:${agent.name}`"
                >
                  {{ agent.name }}
                </option>
              </optgroup>
              <option
                v-if="responderUnavailable"
                :value="realtime.selectedResponder.value"
              >
                {{ realtime.selectedResponderLabel.value }} (unavailable)
              </option>
            </select>
            <svg
              class="pointer-events-none absolute right-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-subtle-foreground"
              viewBox="0 0 16 16"
              fill="none"
              stroke="currentColor"
              stroke-width="1.5"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <path d="M5 6.5 8 9.5 11 6.5" />
            </svg>
          </div>
          <p v-if="realtime.responderError.value" class="text-xs text-danger">
            {{ realtime.responderError.value }}
          </p>
        </div>

        <div
          v-else
          class="flex min-w-0 flex-col gap-1.5"
        >
          <span class="text-xs font-medium text-subtle-foreground">
            Active profile
          </span>
          <div
            class="flex h-9 items-center justify-between gap-2 rounded-md border border-border bg-surface-muted/40 px-3 text-xs text-foreground"
          >
            <span class="truncate font-mono">
              {{ realtime.nativeProfile.value?.endpoint }}
            </span>
            <span class="shrink-0 rounded bg-accent/15 px-1.5 py-0.5 text-[10px] font-semibold uppercase text-accent">
              {{ realtime.sessionParams.value.duplexMode === "half_duplex" ? "Half duplex" : "Full duplex" }}
            </span>
          </div>
        </div>
      </section>

      <section
        v-if="realtime.isNativeMode.value"
        v-show="modelParamsOpen"
        class="halo-surface space-y-3 px-3.5 py-3"
        aria-label="Full-duplex model parameters"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 class="text-xs font-semibold uppercase tracking-wide text-foreground">
              Model parameters ({{ realtime.nativeProfile.value?.name }})
            </h2>
            <p class="text-xs text-muted-foreground">
              Edit parameters before starting a session. Apply for this session or save back to the profile.
            </p>
          </div>
          <div class="flex items-center gap-2">
            <span
              v-if="realtime.nativeSaveMessage.value"
              class="text-xs text-success"
            >{{ realtime.nativeSaveMessage.value }}</span>
            <AppButton
              size="xs"
              variant="neutral"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              @click="realtime.resetSessionParams"
            >
              Reset
            </AppButton>
            <AppButton
              size="xs"
              variant="accent"
              :loading="realtime.nativeSavingProfile.value"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              @click="realtime.saveSessionParamsToProfile"
            >
              Save to profile
            </AppButton>
          </div>
        </div>

        <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <div class="space-y-1">
            <label for="rt-live-duplex" class="text-[11px] font-medium text-subtle-foreground">Duplex mode</label>
            <select
              id="rt-live-duplex"
              v-model="realtime.sessionParams.value.duplexMode"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              class="realtime-select h-8 w-full rounded-md border border-border bg-input px-2.5 text-xs text-foreground"
            >
              <option value="full_duplex">Full duplex</option>
              <option value="half_duplex">Half duplex</option>
            </select>
          </div>

          <div class="space-y-1">
            <label for="rt-live-input-mode" class="text-[11px] font-medium text-subtle-foreground">Input modality</label>
            <select
              id="rt-live-input-mode"
              v-model="realtime.sessionParams.value.inputMode"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              class="realtime-select h-8 w-full rounded-md border border-border bg-input px-2.5 text-xs text-foreground"
            >
              <option value="audio">Audio only</option>
              <option value="audio_video">Audio + Camera video</option>
            </select>
          </div>

          <div class="space-y-1">
            <label for="rt-live-chunk" class="text-[11px] font-medium text-subtle-foreground">Chunk cadence (ms)</label>
            <input
              id="rt-live-chunk"
              v-model.number="realtime.sessionParams.value.chunkMs"
              type="number"
              min="100"
              max="2000"
              step="50"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              class="h-8 w-full rounded-md border border-border bg-input px-2.5 text-xs text-foreground"
            />
          </div>

          <div class="space-y-1">
            <label for="rt-live-tool-policy" class="text-[11px] font-medium text-subtle-foreground">Tools</label>
            <select
              id="rt-live-tool-policy"
              v-model="realtime.sessionParams.value.toolPolicy"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              class="realtime-select h-8 w-full rounded-md border border-border bg-input px-2.5 text-xs text-foreground"
            >
              <option value="none">No tools</option>
              <option value="any">Allow any tool</option>
              <option value="allow-list">
                Allow list ({{ (realtime.sessionParams.value.toolAllowList || []).length }})
              </option>
            </select>
          </div>

          <div
            v-if="realtime.nativeAdapter.value?.capabilities.supportsVoiceField"
            class="space-y-1"
          >
            <label for="rt-live-voice" class="text-[11px] font-medium text-subtle-foreground">Voice</label>
            <input
              id="rt-live-voice"
              v-model="realtime.sessionParams.value.voice"
              type="text"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              class="h-8 w-full rounded-md border border-border bg-input px-2.5 text-xs text-foreground"
            />
          </div>

          <template v-if="realtime.nativeAdapter.value?.capabilities.supportsBudgets">
            <div class="space-y-1">
              <label for="rt-live-b-listen" class="text-[11px] font-medium text-subtle-foreground">Budgets (listening)</label>
              <input
                id="rt-live-b-listen"
                :value="(realtime.sessionParams.value.nonSpokenBudgetsWhileListening || [8]).join(', ')"
                type="text"
                :disabled="realtime.callActive.value || realtime.connecting.value"
                class="h-8 w-full rounded-md border border-border bg-input px-2.5 font-mono text-xs text-foreground"
                @change="updateListeningBudgets"
              />
            </div>

            <div class="space-y-1">
              <label for="rt-live-b-speak" class="text-[11px] font-medium text-subtle-foreground">Budgets (speaking)</label>
              <input
                id="rt-live-b-speak"
                :value="(realtime.sessionParams.value.nonSpokenBudgetsWhileSpeaking || [8]).join(', ')"
                type="text"
                :disabled="realtime.callActive.value || realtime.connecting.value"
                class="h-8 w-full rounded-md border border-border bg-input px-2.5 font-mono text-xs text-foreground"
                @change="updateSpeakingBudgets"
              />
            </div>
          </template>
        </div>

        <div class="space-y-1">
          <label for="rt-live-prompt" class="text-[11px] font-medium text-subtle-foreground">
            Full-duplex system prompt
          </label>
          <textarea
            id="rt-live-prompt"
            v-model="realtime.sessionParams.value.systemPrompt"
            rows="2"
            :disabled="realtime.callActive.value || realtime.connecting.value"
            class="w-full rounded-md border border-border bg-input px-2.5 py-1.5 text-xs text-foreground"
          ></textarea>
        </div>

        <div class="flex flex-wrap gap-4 text-xs text-foreground">
          <label class="flex items-center gap-1.5">
            <input
              v-model="realtime.sessionParams.value.useTts"
              type="checkbox"
              :disabled="realtime.callActive.value || realtime.connecting.value"
            />
            Use TTS
          </label>
          <label class="flex items-center gap-1.5">
            <input
              v-model="realtime.sessionParams.value.generateAudio"
              type="checkbox"
              :disabled="realtime.callActive.value || realtime.connecting.value"
            />
            Generate audio
          </label>
          <label class="flex items-center gap-1.5">
            <input
              v-model="realtime.sessionParams.value.fcDuplex"
              type="checkbox"
              :disabled="realtime.callActive.value || realtime.connecting.value"
            />
            Function-calling duplex
          </label>
          <label
            v-if="realtime.sessionParams.value.toolPolicy !== 'none'"
            class="flex items-center gap-1.5"
          >
            <input
              v-model="realtime.sessionParams.value.toolSearch"
              type="checkbox"
              :disabled="realtime.callActive.value || realtime.connecting.value"
            />
            Tool search
          </label>
          <label class="flex items-center gap-1.5">
            <input
              :checked="realtime.sessionParams.value.persistTranscript !== false"
              type="checkbox"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              @change="realtime.sessionParams.value.persistTranscript = ($event.target as HTMLInputElement).checked"
            />
            Save transcript to Chat
          </label>
        </div>
      </section>

      <section
        v-show="audioOpen"
        class="halo-surface grid shrink-0 gap-x-3 gap-y-2 px-3.5 py-2.5 md:grid-cols-[minmax(0,1.4fr)_minmax(175px,1fr)_auto] md:items-end"
        aria-label="Realtime audio setup"
      >
        <div class="flex min-w-0 flex-col gap-1.5">
          <label
            for="realtime-microphone"
            class="text-xs font-medium text-subtle-foreground"
          >
            Microphone
          </label>
          <div class="relative min-w-0">
            <select
              id="realtime-microphone"
              class="realtime-select halo-focus h-9 w-full min-w-0 appearance-none truncate rounded-md border border-border bg-input pl-3 pr-8 text-sm text-foreground disabled:cursor-not-allowed disabled:opacity-60"
              :value="realtime.audioSettings.value.inputDeviceId"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              @change="selectInputDevice"
            >
              <option value="">System microphone</option>
              <option
                v-for="(device, index) in realtime.audioInputs.value"
                :key="device.deviceId || `microphone-${index}`"
                :value="device.deviceId"
              >
                {{ device.label || `Microphone ${index + 1}` }}
              </option>
            </select>
            <svg
              class="pointer-events-none absolute right-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-subtle-foreground"
              viewBox="0 0 16 16"
              fill="none"
              stroke="currentColor"
              stroke-width="1.5"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <path d="M5 6.5 8 9.5 11 6.5" />
            </svg>
          </div>
        </div>

        <div class="flex min-w-0 flex-col gap-1.5">
          <label
            for="realtime-noise-mode"
            class="text-xs font-medium text-subtle-foreground"
          >
            Noise suppression
          </label>
          <div class="relative min-w-0">
            <select
              id="realtime-noise-mode"
              class="realtime-select halo-focus h-9 w-full min-w-0 appearance-none truncate rounded-md border border-border bg-input pl-3 pr-8 text-sm text-foreground disabled:cursor-not-allowed disabled:opacity-60"
              :value="realtime.audioSettings.value.suppressionMode"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              @change="selectSuppressionMode"
            >
              <option value="automatic">Automatic</option>
              <option value="standard">Standard</option>
              <option value="strong">Strong</option>
            </select>
            <svg
              class="pointer-events-none absolute right-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-subtle-foreground"
              viewBox="0 0 16 16"
              fill="none"
              stroke="currentColor"
              stroke-width="1.5"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <path d="M5 6.5 8 9.5 11 6.5" />
            </svg>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2 md:justify-end">
          <label
            class="halo-focus flex h-9 shrink-0 cursor-pointer items-center gap-2 rounded-md border border-border bg-input px-3 text-xs font-medium text-foreground"
            :class="{
              'cursor-not-allowed opacity-60':
                realtime.callActive.value || realtime.connecting.value,
            }"
          >
            <input
              type="checkbox"
              class="h-3.5 w-3.5 accent-[rgb(var(--color-accent))]"
              :checked="realtime.audioSettings.value.autoGainControl"
              :disabled="realtime.callActive.value || realtime.connecting.value"
              @change="toggleAutoGain"
            />
            Auto gain
          </label>
          <AppButton
            v-if="realtime.callActive.value"
            size="sm"
            variant="neutral"
            class="h-9 shrink-0"
            :loading="realtime.calibrating.value"
            :disabled="realtime.phase.value !== 'listening'"
            @click="realtime.calibrateRoomNoise"
          >
            Calibrate room
          </AppButton>
        </div>

        <p
          class="text-xs leading-5 text-muted-foreground md:col-span-3"
          aria-live="polite"
        >
          {{ suppressionDescription }}
        </p>
      </section>

      <p
        v-if="realtime.captureCapabilityWarning.value"
        class="shrink-0 px-1 text-xs text-warning"
        role="status"
      >
        {{ realtime.captureCapabilityWarning.value }}
      </p>

      <div
        class="grid min-h-[330px] flex-1 gap-3 lg:grid-rows-1"
        :class="
          transcriptOpen
            ? 'lg:grid-cols-[minmax(0,1.45fr)_minmax(320px,1fr)]'
            : 'grid-cols-1'
        "
      >
        <section
          class="realtime-stage halo-surface relative flex min-h-[330px] min-w-0 flex-col overflow-hidden text-center"
          :data-phase="realtime.phase.value"
        >
          <div
            class="relative flex min-h-0 flex-1 flex-col items-center justify-center overflow-hidden px-6 py-6"
          >
            <div class="relative flex items-center justify-center">
              <div
                class="realtime-aura realtime-aura--outer"
                :class="auraClasses"
                :style="orbStyle"
                aria-hidden="true"
              ></div>
              <div
                class="realtime-aura realtime-aura--inner"
                :class="auraClasses"
                :style="orbStyle"
                aria-hidden="true"
              ></div>
              <div
                class="realtime-orb relative z-10 grid h-24 w-24 shrink-0 place-items-center rounded-full border xl:h-28 xl:w-28"
                :class="orbClasses"
                :style="orbStyle"
              >
                <SolarMicrophone3Bold
                  v-if="
                    !realtime.callActive.value ||
                    realtime.phase.value === 'user-speaking' ||
                    realtime.phase.value === 'muted'
                  "
                  class="h-10 w-10"
                  aria-hidden="true"
                />
                <span v-else class="realtime-wave" aria-hidden="true">
                  <i></i><i></i><i></i><i></i><i></i>
                </span>
              </div>
            </div>

            <p
              role="status"
              class="relative z-10 mt-8 text-lg font-semibold text-foreground"
            >
              {{ realtime.statusLabel.value }}
            </p>
            <p
              class="relative z-10 mt-1.5 max-w-md text-balance text-sm leading-6 text-muted-foreground"
            >
              {{ realtime.statusDetail.value }}
            </p>
            <p
              v-if="realtime.cameraError.value"
              class="relative z-10 mt-2 max-w-md text-balance text-xs leading-5 text-warning"
            >
              {{ realtime.cameraError.value }}
            </p>

            <div
              v-if="realtime.calibrating.value"
              class="relative z-10 mt-5 w-64 max-w-full"
              aria-label="Room noise calibration progress"
            >
              <div class="h-1.5 overflow-hidden rounded-full bg-surface-muted">
                <div
                  class="h-full rounded-full bg-accent transition-[width] duration-100"
                  :style="{
                    width: `${Math.round(realtime.calibrationProgress.value * 100)}%`,
                  }"
                ></div>
              </div>
            </div>

            <div
              v-if="realtime.liveTranscript.value"
              class="relative z-10 mt-5 max-h-28 max-w-lg overflow-y-auto break-words rounded-md border border-border/80 bg-background/70 px-4 py-2.5 text-sm text-foreground"
              aria-live="polite"
            >
              “{{ realtime.liveTranscript.value }}”
            </div>
          </div>

          <div
            class="relative z-10 flex shrink-0 flex-wrap items-center justify-center gap-2 border-t border-border bg-surface px-4 py-3.5"
          >
            <AppButton
              v-if="!realtime.callActive.value"
              variant="accent"
              size="md"
              :loading="realtime.connecting.value"
              :disabled="!realtime.supported"
              @click="realtime.startCall"
            >
              <SolarMicrophone3Bold class="h-4 w-4" aria-hidden="true" />
              Start conversation
            </AppButton>

            <template v-else>
              <AppButton
                :variant="realtime.muted.value ? 'accent' : 'neutral'"
                size="md"
                :pressed="realtime.muted.value"
                :aria-label="
                  realtime.muted.value ? 'Unmute microphone' : 'Mute microphone'
                "
                @click="realtime.toggleMuted"
              >
                <SolarMicrophone3Bold class="h-4 w-4" aria-hidden="true" />
                {{ realtime.muted.value ? "Unmute" : "Mute" }}
              </AppButton>
              <AppButton
                v-if="
                  realtime.isNativeMode.value &&
                  realtime.nativeSessionInputMode.value === 'audio_video'
                "
                :variant="realtime.cameraEnabled.value ? 'accent' : 'neutral'"
                size="md"
                :pressed="realtime.cameraEnabled.value"
                @click="realtime.toggleCamera"
              >
                {{ realtime.cameraEnabled.value ? "Camera on" : "Camera off" }}
              </AppButton>
              <AppButton
                v-if="
                  realtime.phase.value === 'thinking' ||
                  realtime.phase.value === 'assistant-speaking'
                "
                variant="neutral"
                size="md"
                @click="realtime.interruptAssistant"
              >
                <SolarPause class="h-4 w-4" aria-hidden="true" />
                Interrupt
              </AppButton>
              <AppButton variant="danger" size="md" @click="realtime.endCall()">
                <SolarStopBold class="h-4 w-4" aria-hidden="true" />
                End conversation
              </AppButton>
            </template>
          </div>
        </section>

        <section
          v-show="transcriptOpen"
          class="flex min-h-0 min-w-0 flex-col"
        >
          <div
            class="halo-surface flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden"
          >
            <div
              class="flex shrink-0 items-center justify-between gap-2 border-b border-border px-4 py-3"
            >
              <h2 class="text-sm font-semibold text-foreground">
                Call transcript
              </h2>
              <RouterLink
                :to="{ name: 'chat' }"
                class="halo-focus rounded-md px-2 py-1 text-xs font-medium text-accent hover:bg-surface-muted"
              >
                Open in Chat
              </RouterLink>
            </div>

            <div
              v-if="realtime.nativeToolCalls.value.length"
              class="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-border/60 bg-surface-muted/30 px-4 py-2"
              aria-label="Live tool activity"
            >
              <span
                v-for="tool in realtime.nativeToolCalls.value"
                :key="tool.id"
                class="inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 font-mono text-[11px]"
                :class="
                  tool.status === 'error'
                    ? 'border-danger/40 bg-danger/10 text-danger'
                    : tool.status === 'done'
                      ? 'border-success/40 bg-success/10 text-success'
                      : 'border-accent/40 bg-accent/10 text-accent'
                "
              >
                <span
                  class="h-1.5 w-1.5 rounded-full"
                  :class="
                    tool.status === 'error'
                      ? 'bg-danger'
                      : tool.status === 'done'
                        ? 'bg-success'
                        : 'bg-accent halo-pulse'
                  "
                  aria-hidden="true"
                ></span>
                {{ tool.name }}{{ tool.status === "running" ? "…" : tool.status === "error" ? " (failed)" : "" }}
              </span>
            </div>

            <div
              v-if="!realtime.recentMessages.value.length"
              class="m-auto max-w-xs px-4 py-5 text-center text-sm text-muted-foreground"
            >
              Your latest turns will appear here. Pause to send a turn.
            </div>
            <ol
              v-else
              ref="turns"
              class="realtime-transcript min-h-0 flex-1 space-y-4 overflow-y-auto overflow-x-hidden p-4"
              aria-label="Recent voice turns"
              @scroll="trackTranscript"
            >
              <li
                v-for="message in realtime.recentMessages.value"
                :key="message.id"
                class="min-w-0 border-b border-border/50 pb-4 last:border-b-0 last:pb-0"
              >
                <div class="mb-1 flex items-center gap-2">
                  <span
                    class="text-xs font-semibold"
                    :class="
                      message.role === 'user'
                        ? 'text-[rgb(var(--data))]'
                        : 'text-accent'
                    "
                  >
                    {{ message.role === "user" ? "You" : "Manifold" }}
                  </span>
                  <span
                    v-if="message.interrupted"
                    class="font-mono text-[10px] uppercase tracking-wide text-warning"
                  >
                    interrupted
                  </span>
                </div>
                <div
                  v-if="message.role !== 'user' && message.content"
                  class="min-w-0 break-words text-sm leading-6 text-foreground"
                >
                  <RichMarkdown
                    :source="message.content"
                    :streaming="Boolean(message.streaming)"
                  />
                </div>
                <p
                  v-else
                  class="min-w-0 whitespace-pre-wrap break-words text-sm leading-6 text-foreground"
                >
                  {{ message.content || (message.streaming ? "…" : "") }}
                </p>
              </li>
            </ol>
          </div>
        </section>
      </div>

      <aside
        class="flex shrink-0 flex-col gap-2 border-t border-border px-1 pb-1 pt-2.5 text-xs text-muted-foreground"
        aria-label="Realtime privacy and backend information"
      >
        <div
          class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5"
        >
          <div class="flex flex-wrap items-center gap-x-4 gap-y-1">
            <div class="flex items-center gap-2 text-foreground/90">
              <span class="h-2 w-2 shrink-0 rounded-full bg-success"></span>
              <span>Audio stays on this Manifold host</span>
            </div>
            <span
              class="hidden h-3 w-px bg-border sm:inline-block"
              aria-hidden="true"
            ></span>
            <dl class="flex flex-wrap items-baseline gap-x-4 gap-y-1">
              <div class="inline-flex items-baseline gap-1.5">
                <dt class="text-subtle-foreground">Isolation</dt>
                <dd class="font-medium text-foreground">
                  {{ voiceIsolationLabel }}
                </dd>
              </div>
              <div class="inline-flex items-baseline gap-1.5">
                <dt class="text-subtle-foreground">RNNoise</dt>
                <dd class="font-medium text-foreground">
                  {{ denoiserLabel }}
                </dd>
              </div>
              <template v-if="realtime.callActive.value">
                <div class="inline-flex items-baseline gap-1.5">
                  <dt class="text-subtle-foreground">Direction</dt>
                  <dd class="font-medium text-foreground">
                    {{
                      realtime.audioMetrics.value.beamforming
                        ? "Array focus"
                        : "Selected mic"
                    }}
                  </dd>
                </div>
                <div class="inline-flex items-baseline gap-1.5">
                  <dt class="text-subtle-foreground">Voice</dt>
                  <dd class="font-mono text-foreground">
                    {{
                      Math.round(
                        realtime.audioMetrics.value.speechProbability * 100,
                      )
                    }}%
                  </dd>
                </div>
                <div class="inline-flex items-baseline gap-1.5">
                  <dt class="text-subtle-foreground">SNR</dt>
                  <dd class="font-mono text-foreground">
                    {{ realtime.audioMetrics.value.snrDb.toFixed(1) }} dB
                  </dd>
                </div>
                <div class="inline-flex items-baseline gap-1.5">
                  <dt class="text-subtle-foreground">Noise blocked</dt>
                  <dd class="font-mono text-foreground">
                    {{ realtime.audioMetrics.value.rejectedNoiseEvents }}
                  </dd>
                </div>
              </template>
            </dl>
          </div>

          <div class="flex items-center gap-3">
            <span class="text-subtle-foreground">{{ backendSummaryLabel }}</span>
            <AppButton
              variant="ghost"
              size="xs"
              :pressed="detailsOpen"
              :aria-expanded="detailsOpen"
              @click="detailsOpen = !detailsOpen"
              >Audio details</AppButton
            >
          </div>
        </div>

        <div
          v-show="detailsOpen"
          class="flex flex-wrap items-baseline justify-between gap-x-6 gap-y-2 border-t border-border/60 pt-2 text-xs text-muted-foreground"
        >
          <p class="max-w-2xl leading-5">
            WebGPU is preferred automatically. CPU fallback is available. Speech
            during playback starts the next turn after the current sentence.
          </p>
          <dl class="flex flex-wrap items-baseline gap-x-4 gap-y-1">
            <div class="inline-flex items-baseline gap-1.5">
              <dt class="text-subtle-foreground">Input</dt>
              <dd class="max-w-[220px] truncate font-medium text-foreground">
                {{ realtime.selectedInputLabel.value }}
              </dd>
            </div>
            <div class="inline-flex items-baseline gap-1.5">
              <dt class="text-subtle-foreground">Responder</dt>
              <dd class="max-w-[220px] truncate font-medium text-foreground">
                {{ realtime.selectedResponderLabel.value }}
              </dd>
            </div>
          </dl>
        </div>
      </aside>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import SolarMicrophone3Bold from "@/components/icons/SolarMicrophone3Bold.vue";
import SolarPause from "@/components/icons/SolarPause.vue";
import SolarStopBold from "@/components/icons/SolarStopBold.vue";
import AppButton from "@/components/ui/AppButton.vue";
import RichMarkdown from "@/components/chat/RichMarkdown.vue";

import { useRealtimeConversation } from "@/composables/realtime/useRealtimeConversation";
import type { NoiseSuppressionMode } from "@/lib/realtime/settings";

const realtime = useRealtimeConversation();
const audioOpen = ref(true);
const modelParamsOpen = ref(false);
const transcriptOpen = ref(true);
const detailsOpen = ref(false);
const turns = ref<HTMLOListElement>();
let following = true;
function trackTranscript() {
  const el = turns.value;
  if (el) following = el.scrollHeight - el.scrollTop - el.clientHeight < 36;
}
watch(
  () => realtime.activeSessionId.value,
  () => {
    following = true;
  },
);
watch(
  [() => realtime.recentMessages.value.at(-1)?.content, turns, transcriptOpen],
  () => {
    if (following && turns.value && transcriptOpen.value)
      turns.value.scrollTop = turns.value.scrollHeight;
  },
  { flush: "post" },
);

const responderUnavailable = computed(() => {
  const target = realtime.selectedResponder.value;
  if (target === "agent:orchestrator") return false;
  if (target.startsWith("team:")) {
    return !realtime.availableTeams.value.some(
      (team) => `team:${team.name}` === target,
    );
  }
  return !realtime.availableAgents.value.some(
    (agent) => `agent:${agent.name}` === target,
  );
});

const orbStyle = computed(() => ({
  "--voice-scale": String(1 + realtime.audioLevel.value * 0.16),
  "--voice-opacity": String(0.38 + realtime.audioLevel.value * 0.3),
}));

const orbClasses = computed(() => [
  realtime.phase.value === "error"
    ? "border-danger/60 bg-[rgb(var(--color-danger)/0.1)] text-danger"
    : realtime.phase.value === "muted"
      ? "border-border bg-surface-muted text-subtle-foreground"
      : realtime.callActive.value
        ? "border-live/60 bg-[rgb(var(--color-live)/0.12)] text-live"
        : "border-border bg-surface-muted text-muted-foreground",
]);

const auraClasses = computed(() => ({
  "realtime-aura--active":
    realtime.callActive.value && realtime.phase.value !== "muted",
  "realtime-aura--speaking":
    realtime.phase.value === "user-speaking" ||
    realtime.phase.value === "assistant-speaking",
  "realtime-aura--error": realtime.phase.value === "error",
}));

const statusPillClasses = computed(() => {
  if (realtime.phase.value === "error") {
    return "border-danger/40 bg-[rgb(var(--color-danger)/0.1)] text-danger";
  }
  if (realtime.phase.value === "muted") {
    return "border-border bg-surface-muted text-subtle-foreground";
  }
  if (realtime.callActive.value) {
    return "border-live/40 bg-[rgb(var(--color-live)/0.1)] text-live";
  }
  return "border-border bg-surface-muted text-muted-foreground";
});

const statusDotClasses = computed(() => {
  if (realtime.phase.value === "error") return "bg-danger";
  if (realtime.phase.value === "muted") return "bg-subtle-foreground";
  if (realtime.callActive.value) return "bg-live halo-pulse";
  return "bg-subtle-foreground";
});

const suppressionDescription = computed(() => {
  switch (realtime.audioSettings.value.suppressionMode) {
    case "strong":
      return "Strong uses local RNNoise and disables overlapping browser suppression.";
    case "standard":
      return "Standard uses the browser's built-in echo and noise processing.";
    default:
      return "Automatic prefers native voice isolation and activates RNNoise when isolation is unavailable.";
  }
});

const voiceIsolationLabel = computed(() => {
  const applied = realtime.appliedCaptureSettings.value?.voiceIsolation;
  if (applied === true) return "Active";
  if (!realtime.captureCapabilities.value.voiceIsolation) return "Unavailable";
  return realtime.callActive.value ? "Not applied" : "Supported";
});

const denoiserLabel = computed(() => {
  switch (realtime.denoiserStatus.value) {
    case "loading":
      return "Loading";
    case "active":
      return "Active";
    case "fallback":
      return "Bypassed";
    default:
      if (
        !realtime.callActive.value &&
        (realtime.audioSettings.value.suppressionMode === "strong" ||
          (realtime.audioSettings.value.suppressionMode === "automatic" &&
            !realtime.captureCapabilities.value.voiceIsolation))
      ) {
        return "On start";
      }
      return "Not needed";
  }
});

const backendSummaryLabel = computed(() => {
  if (realtime.isNativeMode.value && realtime.nativeProfile.value) {
    const adapter =
      realtime.nativeAdapter.value?.displayName ||
      realtime.nativeProfile.value.adapter;
    return `${realtime.nativeProfile.value.name} · ${adapter}`;
  }
  return "Moonshine STT · Supertonic TTS";
});

function selectConversation(event: Event) {
  const target = event.target as HTMLSelectElement;
  realtime.selectConversation(target.value);
}

function selectEngine(event: Event) {
  const target = event.target as HTMLSelectElement;
  realtime.selectEngine(target.value);
  if (target.value.startsWith("profile:")) {
    modelParamsOpen.value = true;
  }
}

function parseBudgetInput(raw: string): number[] {
  const nums = raw
    .split(",")
    .map((s) => Number.parseInt(s.trim(), 10))
    .filter((n) => Number.isFinite(n) && n >= 0 && n <= 1024);
  return nums.length > 0 ? nums : [8];
}

function updateListeningBudgets(event: Event) {
  realtime.sessionParams.value.nonSpokenBudgetsWhileListening =
    parseBudgetInput((event.target as HTMLInputElement).value);
}

function updateSpeakingBudgets(event: Event) {
  realtime.sessionParams.value.nonSpokenBudgetsWhileSpeaking =
    parseBudgetInput((event.target as HTMLInputElement).value);
}

function selectResponder(event: Event) {
  void realtime.setResponder((event.target as HTMLSelectElement).value);
}

function selectInputDevice(event: Event) {
  realtime.setInputDevice((event.target as HTMLSelectElement).value);
}

function selectSuppressionMode(event: Event) {
  realtime.setSuppressionMode(
    (event.target as HTMLSelectElement).value as NoiseSuppressionMode,
  );
}

function toggleAutoGain(event: Event) {
  realtime.setAutoGainControl((event.target as HTMLInputElement).checked);
}
</script>

<style scoped>
@media (max-width: 1023px) {
  .realtime-view > div {
    height: auto;
  }
  [aria-label="Recent voice turns"] {
    max-height: 22rem;
  }
}

.realtime-stage {
  isolation: isolate;
}

.realtime-select {
  line-height: 1.25rem;
}

.realtime-aura {
  position: absolute;
  top: 50%;
  left: 50%;
  z-index: 0;
  border-radius: 9999px;
  pointer-events: none;
  transform: translate(-50%, -50%) scale(var(--voice-scale, 1));
  background: transparent;
  transition:
    transform 90ms linear,
    border-color 180ms ease,
    opacity 180ms ease;
}

.realtime-aura--inner {
  width: 148px;
  height: 148px;
  border: 1px solid rgb(var(--color-border) / 0.85);
  opacity: 0.6;
}

.realtime-aura--outer {
  width: 212px;
  height: 212px;
  border: 1px solid rgb(var(--color-border) / 0.5);
  opacity: 0.4;
}

.realtime-aura--active.realtime-aura--inner {
  border-color: rgb(var(--color-live) / 0.5);
  animation: realtime-breathe 3.2s ease-in-out infinite;
}

.realtime-aura--active.realtime-aura--outer {
  border-color: rgb(var(--color-live) / 0.3);
  animation: realtime-breathe 3.2s ease-in-out infinite;
  animation-delay: -0.6s;
}

.realtime-aura--speaking.realtime-aura--inner {
  border-color: rgb(var(--color-live) / 0.72);
  opacity: var(--voice-opacity, 0.55);
}

.realtime-aura--speaking.realtime-aura--outer {
  border-color: rgb(var(--color-live) / 0.42);
  opacity: var(--voice-opacity, 0.4);
}

.realtime-aura--error {
  border-color: rgb(var(--color-danger) / 0.45);
}

.realtime-orb {
  transform: scale(var(--voice-scale, 1));
  transition:
    transform 90ms linear,
    color 180ms ease,
    border-color 180ms ease,
    background-color 180ms ease;
}

.realtime-wave {
  display: flex;
  height: 2.5rem;
  align-items: center;
  gap: 0.28rem;
}

.realtime-wave i {
  display: block;
  width: 0.22rem;
  height: 28%;
  border-radius: 9999px;
  background: currentColor;
  animation: realtime-wave 1.15s ease-in-out infinite;
}

.realtime-wave i:nth-child(2),
.realtime-wave i:nth-child(4) {
  animation-delay: -0.22s;
}

.realtime-wave i:nth-child(3) {
  animation-delay: -0.4s;
}

.realtime-transcript :deep(.chat-markdown) {
  white-space: normal;
  overflow-wrap: anywhere;
  word-break: break-word;
}

.realtime-transcript :deep(.chat-markdown p) {
  margin: 0 0 0.65rem;
}

.realtime-transcript :deep(.chat-markdown p:last-child) {
  margin-bottom: 0;
}

.realtime-transcript :deep(.chat-markdown ul),
.realtime-transcript :deep(.chat-markdown ol) {
  margin: 0 0 0.65rem;
  padding-left: 1.25rem;
  list-style-position: outside;
}

.realtime-transcript :deep(.chat-markdown ul) {
  list-style-type: disc;
}

.realtime-transcript :deep(.chat-markdown ol) {
  list-style-type: decimal;
}

.realtime-transcript :deep(.chat-markdown li) {
  margin-bottom: 0.25rem;
}

.realtime-transcript :deep(.chat-markdown h1),
.realtime-transcript :deep(.chat-markdown h2),
.realtime-transcript :deep(.chat-markdown h3),
.realtime-transcript :deep(.chat-markdown h4),
.realtime-transcript :deep(.chat-markdown h5),
.realtime-transcript :deep(.chat-markdown h6) {
  margin: 0.9rem 0 0.45rem;
  font-weight: 600;
  line-height: 1.3;
  color: rgb(var(--color-foreground));
}

.realtime-transcript :deep(.chat-markdown h1) {
  font-size: 1.05rem;
}

.realtime-transcript :deep(.chat-markdown h2) {
  font-size: 0.95rem;
}

.realtime-transcript :deep(.chat-markdown h3) {
  font-size: 0.875rem;
}

.realtime-transcript :deep(.chat-markdown h4),
.realtime-transcript :deep(.chat-markdown h5),
.realtime-transcript :deep(.chat-markdown h6) {
  font-size: 0.8125rem;
}

.realtime-transcript :deep(.chat-markdown code) {
  font-family: var(--font-mono);
  font-size: 0.8125rem;
  background: rgb(var(--color-surface-muted));
  border-radius: 0.25rem;
  padding: 0.1rem 0.3rem;
}

.realtime-transcript :deep(.chat-markdown pre) {
  margin: 0 0 0.75rem;
  max-width: 100%;
  overflow-x: auto;
  border-radius: 0.375rem;
  background: rgb(var(--color-surface-muted) / 0.78);
  padding: 0.65rem 0.75rem;
}

.realtime-transcript :deep(.chat-markdown pre code) {
  background: transparent;
  padding: 0;
}

.realtime-transcript :deep(.chat-markdown .md-table-scroll) {
  max-width: 100%;
  overflow-x: auto;
  margin: 0 0 0.75rem;
  border: 1px solid rgb(var(--color-border));
  border-radius: var(--r-md);
  background: rgb(var(--color-background) / 0.35);
}

.realtime-transcript :deep(.chat-markdown table) {
  width: 100%;
  min-width: 100%;
  max-width: none;
  border-collapse: collapse;
  font-size: 0.8125rem;
  line-height: 1.45;
}

.realtime-transcript :deep(.chat-markdown th),
.realtime-transcript :deep(.chat-markdown td) {
  padding: 0.45rem 0.625rem;
  text-align: left;
  vertical-align: top;
  border-bottom: 1px solid rgb(var(--color-border) / 0.65);
  overflow-wrap: break-word;
}

.realtime-transcript :deep(.chat-markdown tr:last-child td) {
  border-bottom: 0;
}

.realtime-transcript :deep(.chat-markdown th) {
  font-size: 0.75rem;
  font-weight: 600;
  color: rgb(var(--color-muted-foreground));
  background: rgb(var(--color-surface-muted) / 0.6);
  white-space: nowrap;
}

.realtime-transcript :deep(.chat-markdown img) {
  max-width: 100%;
}

@keyframes realtime-breathe {
  0%,
  100% {
    opacity: 0.25;
  }
  50% {
    opacity: 0.55;
  }
}

@keyframes realtime-wave {
  0%,
  100% {
    height: 24%;
  }
  50% {
    height: 92%;
  }
}

@media (prefers-reduced-motion: reduce) {
  .realtime-aura--active,
  .realtime-wave i {
    animation: none;
  }
}
</style>
