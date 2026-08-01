<template>
  <div class="native-view flex h-full min-h-0 overflow-hidden">
    <!-- Sidebar navigation -->
    <aside
      class="halo-hairline-r w-60 shrink-0 space-y-4 overflow-y-auto p-4 pr-5"
    >
      <nav class="space-y-1">
        <button
          v-for="s in sections"
          :key="s.key"
          type="button"
          @click="activeSection = s.key"
          :class="[
            'w-full text-left rounded-md px-3 py-2 text-sm transition',
            activeSection === s.key
              ? 'bg-accent text-accent-foreground font-semibold'
              : 'hover:bg-surface-muted/60 text-foreground',
          ]"
        >
          {{ s.label }}
        </button>
      </nav>
      <div class="pt-4 border-t border-border/50 space-y-2">
        <p class="text-xs text-subtle-foreground">
          App settings are stored locally. Runtime configuration is loaded from
          the server.
        </p>
        <div class="flex gap-2 flex-wrap">
          <button
            type="button"
            class="rounded border border-border/70 px-2 py-1 text-xs hover:border-border"
            @click="resetToDefaults"
          >
            Reset App
          </button>
          <button
            type="button"
            class="rounded bg-accent px-2 py-1 text-xs font-semibold text-accent-foreground hover:bg-accent/90"
            @click="persist"
          >
            Save App
          </button>
        </div>
      </div>
    </aside>

    <!-- Main content -->
    <form
      class="flex-1 overflow-auto pl-6 pr-1 space-y-6"
      @submit.prevent="saveAgentdSettings"
    >
      <div class="flex items-center justify-between gap-4 flex-wrap">
        <div class="space-y-1">
          <h2 class="text-xl font-semibold text-foreground">
            {{ currentSectionLabel }}
          </h2>
          <p
            class="text-xs text-subtle-foreground"
            v-if="sectionDescriptions[activeSection]"
          >
            {{ sectionDescriptions[activeSection] }}
          </p>
        </div>
        <div class="flex items-center gap-2 flex-wrap">
          <span v-if="agentdSaveError" class="text-xs text-danger-foreground">{{
            agentdSaveError
          }}</span>
          <span
            v-else-if="agentdSuccess"
            class="text-xs text-accent-foreground"
            >{{ agentdSuccess }}</span
          >
          <button
            type="button"
            class="rounded border border-border/70 px-3 py-2 text-xs font-semibold hover:border-border disabled:opacity-50"
            @click="loadAgentdSettings"
            :disabled="agentdLoading || agentdSaving"
          >
            Reload
          </button>
          <button
            type="submit"
            class="rounded bg-accent px-4 py-2 text-xs font-semibold text-accent-foreground hover:bg-accent/90 disabled:opacity-60"
            :disabled="agentdSaving"
          >
            {{ agentdSaving ? "Saving…" : "Save Changes" }}
          </button>
        </div>
      </div>

      <div
        v-if="agentdLoadError"
        class="flex items-center justify-between gap-3 rounded-md border border-danger/60 bg-danger/10 p-3 text-sm text-danger-foreground"
      >
        <span>{{ agentdLoadError }}</span>
        <button
          type="button"
          class="rounded border border-danger/40 px-2 py-1 text-xs font-semibold hover:border-danger"
          @click="loadAgentdSettings"
        >
          Retry
        </button>
      </div>
      <div v-if="agentdLoading" class="text-sm text-subtle-foreground">
        Loading configuration…
      </div>

      <!-- General (Application + high-level) -->
      <template v-if="activeSection === 'general'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Application (Client)
          </legend>
          <div class="grid gap-4 grid-cols-2">
            <div class="space-y-1">
              <label
                for="api-url"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >API Base URL</label
              >
              <input
                id="api-url"
                v-model="apiUrl"
                type="url"
                placeholder="https://localhost:32180/api"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40"
              />
            </div>
            <div class="space-y-1">
              <label
                for="ui-theme"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Theme</label
              >
              <DropdownSelect
                id="ui-theme"
                v-model="selectedThemeId"
                :options="themeDropdownOptions"
                size="sm"
                class="w-full"
                aria-label="Theme"
              />
            </div>
          </div>
          <div class="rounded border border-border/70 bg-surface-muted/40 p-3">
            <div class="flex items-center justify-between gap-3">
              <div>
                <p class="text-sm font-medium text-foreground">
                  Subscription accounts
                </p>
                <p class="text-xs text-subtle-foreground">
                  Connect a ChatGPT or Claude subscription without storing an
                  API key.
                </p>
              </div>
              <button
                type="button"
                class="rounded border border-border px-2.5 py-1.5 text-xs"
                @click="loadProviderAccounts"
              >
                Refresh
              </button>
            </div>
            <div class="mt-3 space-y-2">
              <div
                v-for="account in providerAccounts"
                :key="account.provider"
                class="flex items-center justify-between gap-3 text-sm"
              >
                <div>
                  <span class="font-medium text-foreground">{{
                    accountLabel(account.provider)
                  }}</span>
                  <span class="ml-2 text-xs text-subtle-foreground">
                    {{
                      account.signed_in
                        ? account.email || account.org_name || "Connected"
                        : "Not connected"
                    }}
                  </span>
                </div>
                <div class="flex gap-2">
                  <button
                    type="button"
                    class="shrink-0 rounded border border-accent px-2 py-1 text-xs font-medium text-accent"
                    @click="connectProviderAccount(account.provider)"
                  >
                    {{ account.signed_in ? "Reconnect" : "Connect" }}
                  </button>
                  <button
                    v-if="account.signed_in"
                    type="button"
                    class="shrink-0 rounded border border-danger/60 px-2 py-1 text-xs font-medium text-danger transition-colors hover:bg-danger/10"
                    @click="disconnectProviderAccount(account.provider)"
                  >
                    Sign out
                  </button>
                </div>
              </div>
            </div>
            <p
              v-if="providerAccountStatus"
              class="mt-2 text-xs text-subtle-foreground"
            >
              {{ providerAccountStatus }}
            </p>
          </div>
        </fieldset>
        <fieldset v-if="appHost === 'desktop'" class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Desktop Notifications
          </legend>
          <div
            class="flex items-center justify-between gap-4 rounded-lg border border-border/70 bg-surface-muted/35 p-4"
          >
            <div class="min-w-0 space-y-1">
              <div class="flex items-center gap-2">
                <span class="text-sm font-medium text-foreground"
                  >Completed responses</span
                >
                <span
                  class="rounded-full border border-border/70 px-2 py-0.5 font-mono text-[10px] uppercase tracking-[0.1em] text-subtle-foreground"
                >
                  {{ desktopNotificationStatusLabel }}
                </span>
              </div>
              <p class="text-xs text-subtle-foreground">
                {{ desktopNotificationStatusDescription }}
              </p>
              <p
                v-if="desktopNotificationError"
                class="text-xs text-danger-foreground"
              >
                {{ desktopNotificationError }}
              </p>
            </div>
            <button
              type="button"
              class="shrink-0 rounded border border-border/70 px-3 py-2 text-xs font-semibold hover:border-border disabled:cursor-not-allowed disabled:opacity-50"
              :disabled="
                desktopNotificationBusy ||
                desktopNotificationsState === 'unavailable'
              "
              @click="toggleDesktopNotifications"
            >
              {{ desktopNotificationButtonLabel }}
            </button>
          </div>
          <p class="text-xs text-subtle-foreground">
            Manifold asks macOS for permission only when you enable this
            setting. Notifications are sent only when a chat response finishes
            while the app is not active.
          </p>
        </fieldset>
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Runtime Overview
          </legend>
          <p class="text-xs text-subtle-foreground">
            High level runtime identifiers used for telemetry & logs.
          </p>
          <div class="grid gap-4 grid-cols-3">
            <div class="space-y-1">
              <label
                for="otel-service"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Service Name</label
              >
              <input
                id="otel-service"
                type="text"
                v-model="agentdSettings.otelServiceName"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="service-version"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Version</label
              >
              <input
                id="service-version"
                type="text"
                v-model="agentdSettings.serviceVersion"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="environment"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Environment</label
              >
              <input
                id="environment"
                type="text"
                v-model="agentdSettings.environment"
                placeholder="dev"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
          </div>
        </fieldset>
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Interactive Tools
          </legend>
          <p class="text-xs text-subtle-foreground">
            Defaults for agents that can pause to ask the user for missing
            information.
          </p>
          <label class="inline-flex items-center gap-2">
            <input
              id="request-info-enabled"
              type="checkbox"
              class="h-4 w-4"
              v-model="agentdSettings.requestInfoEnabled"
            />
            <span class="text-sm text-foreground">Enable request_info</span>
          </label>
        </fieldset>
      </template>

      <!-- Primary LLM -->
      <template v-if="activeSection === 'llm'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Primary LLM Provider
          </legend>
          <p class="text-xs text-subtle-foreground">
            One provider powers chat, summarization, and specialists by default.
          </p>
          <div class="grid gap-4 grid-cols-2">
            <div class="space-y-1">
              <label
                for="llm-provider"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Provider</label
              >
              <select
                id="llm-provider"
                v-model="agentdSettings.llmProvider"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              >
                <option value="openai">OpenAI / compatible</option>
                <option value="openai-account">ChatGPT subscription</option>
                <option value="anthropic">Anthropic</option>
                <option value="anthropic-account">Claude subscription</option>
                <option value="google">Google</option>
                <option value="local">Local</option>
              </select>
            </div>
            <div class="space-y-1">
              <label
                for="llm-model"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Model</label
              >
              <input
                id="llm-model"
                type="text"
                v-model="agentdSettings.llmModel"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="llm-key"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >API Key</label
              >
              <input
                id="llm-key"
                type="password"
                autocomplete="off"
                v-model="agentdSettings.llmApiKey"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="llm-base"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Base URL</label
              >
              <input
                id="llm-base"
                type="url"
                v-model="agentdSettings.llmBaseUrl"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
          </div>
        </fieldset>
        <ConfigGroupsForm
          :config="agentdSettings.serverConfig"
          :groups="providerConfigGroups"
          :saving="agentdSaving"
          @save="saveConfigGroup"
        />
      </template>

      <!-- Memory -->
      <template v-if="activeSection === 'memory'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Agent Memory
          </legend>
          <p class="text-xs text-subtle-foreground">
            Leave memory off until the core chat path works. Enabling memory
            activates evolving memory, beliefs, and MAGMA.
          </p>
          <label class="inline-flex items-center gap-2">
            <input
              id="memory-enabled"
              type="checkbox"
              class="h-4 w-4"
              v-model="agentdSettings.memoryEnabled"
            />
            <span class="text-sm text-foreground">Enable memory</span>
          </label>
          <p
            v-if="agentdSettings.memoryEnabled"
            class="text-xs text-subtle-foreground"
          >
            Configure the embedding endpoint under the Embeddings section. It is
            only used while memory is enabled.
          </p>
        </fieldset>
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Memory configuration
          </legend>
          <p class="text-xs text-subtle-foreground">
            Configure each memory subsystem independently. These settings stay
            visible even when memory is disabled, so the next enablement is
            predictable.
          </p>
          <ConfigGroupsForm
            :config="agentdSettings.serverConfig"
            :groups="memoryConfigGroups"
            :saving="agentdSaving"
            @save="saveConfigGroup"
          />
        </fieldset>
      </template>

      <!-- Summarization -->
      <template v-if="activeSection === 'summarization'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Conversation Summarization
          </legend>
          <div class="flex items-center gap-2">
            <input
              id="summary-enabled"
              type="checkbox"
              class="h-4 w-4"
              v-model="agentdSettings.summaryEnabled"
            />
            <label for="summary-enabled" class="text-sm text-foreground"
              >Enable rolling summaries</label
            >
          </div>
          <div class="grid gap-4 grid-cols-4">
            <div class="space-y-1">
              <label
                for="summary-provider"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Provider</label
              >
              <input
                id="summary-provider"
                v-model="agentdSettings.summaryProvider"
                type="text"
                placeholder="openai"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="summary-model"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Model</label
              >
              <input
                id="summary-model"
                v-model="agentdSettings.summaryModel"
                type="text"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1 col-span-2">
              <label
                for="summary-url"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Base URL</label
              >
              <input
                id="summary-url"
                v-model="agentdSettings.summaryUrl"
                type="url"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1 col-span-2">
              <label
                for="summary-context-window"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Chat Context</label
              >
              <input
                id="summary-context-window"
                type="number"
                min="0"
                v-model.number="agentdSettings.summaryContextWindowTokens"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
              <p class="text-xs text-subtle-foreground">
                Primary chat summary window. With the current reserve, the
                effective trigger budget is {{ summaryTokenBudgetLabel }}
                tokens.
              </p>
            </div>
            <div class="space-y-1 col-span-2">
              <label
                for="summary-reserve-buffer"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Reserve Output Tokens</label
              >
              <input
                id="summary-reserve-buffer"
                type="number"
                min="0"
                v-model.number="agentdSettings.summaryReserveBufferTokens"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
              <p class="text-xs text-subtle-foreground">
                Summaries are triggered automatically when the chat approaches
                the model context window. This reserve keeps token budget
                available for the model response.
              </p>
            </div>
            <div class="space-y-1 col-span-2">
              <label
                for="summary-plain-text-context-window"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Plain Summary Context Window</label
              >
              <input
                id="summary-plain-text-context-window"
                type="number"
                min="0"
                v-model.number="
                  agentdSettings.summaryPlainTextContextWindowTokens
                "
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
              <p class="text-xs text-subtle-foreground">
                Optional global trigger budget for portable plain-text
                summaries. Lower values force earlier summarization for
                summary-only models; 0 falls back to the summary model context
                size.
              </p>
            </div>
            <div class="space-y-1">
              <label
                for="summary-min-keep-last"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Min Tail Messages</label
              >
              <input
                id="summary-min-keep-last"
                type="number"
                min="0"
                v-model.number="agentdSettings.summaryMinKeepLastMessages"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="summary-max-keep-last"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Max Tail Messages</label
              >
              <input
                id="summary-max-keep-last"
                type="number"
                min="0"
                v-model.number="agentdSettings.summaryMaxKeepLastMessages"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="summary-max-chunk"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Chunk Budget</label
              >
              <input
                id="summary-max-chunk"
                type="number"
                min="0"
                v-model.number="agentdSettings.summaryMaxSummaryChunkTokens"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="summary-call-timeout"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Timeout Seconds</label
              >
              <input
                id="summary-call-timeout"
                type="number"
                min="0"
                v-model.number="agentdSettings.summaryCallTimeoutSeconds"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
          </div>
        </fieldset>
      </template>

      <!-- Prompts -->

      <template v-if="activeSection === 'lexminify'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Lexical context minification
          </legend>
          <p class="text-xs text-subtle-foreground">
            Deterministic character/word-level densification of provider-visible
            message copies. Permanent chat history is never rewritten. Leave
            disabled unless you want progressive compression (levels 1–6).
          </p>
          <div class="flex items-center gap-2">
            <input
              id="lexminify-enabled"
              type="checkbox"
              class="h-4 w-4"
              v-model="agentdSettings.lexMinifyEnabled"
            />
            <label for="lexminify-enabled" class="text-sm text-foreground"
              >Enable lex minify</label
            >
          </div>
          <div class="grid gap-4 grid-cols-3">
            <div class="space-y-1">
              <label
                for="lexminify-level"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Level (0–6)</label
              >
              <input
                id="lexminify-level"
                type="number"
                min="0"
                max="6"
                v-model.number="agentdSettings.lexMinifyLevel"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                :disabled="!agentdSettings.lexMinifyEnabled"
              />
              <p class="text-xs text-subtle-foreground">
                0 off/implicit. When enabled with 0, the server applies
                recommended level 6 (aggressive). 1 whitespace … 6 densest.
              </p>
            </div>
            <div class="space-y-1">
              <label
                for="lexminify-zones"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Zones bitmask</label
              >
              <input
                id="lexminify-zones"
                type="number"
                min="0"
                v-model.number="agentdSettings.lexMinifyZones"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                :disabled="!agentdSettings.lexMinifyEnabled"
              />
              <p class="text-xs text-subtle-foreground">
                0 uses package defaults (runtime, history, tool, assistant,
                system). Advanced: bitfield of zones.
              </p>
            </div>
            <div class="space-y-1">
              <label
                for="lexminify-current-max"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Current request max</label
              >
              <input
                id="lexminify-current-max"
                type="number"
                min="0"
                max="6"
                v-model.number="agentdSettings.lexMinifyCurrentRequestMaxLevel"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                :disabled="!agentdSettings.lexMinifyEnabled"
              />
              <p class="text-xs text-subtle-foreground">
                Optional cap for [CURRENT REQUEST] when that zone is enabled. 0
                keeps package default (light).
              </p>
            </div>
          </div>
        </fieldset>
      </template>

      <template v-if="activeSection === 'prompts'">
        <fieldset class="space-y-5">
          <legend class="text-sm font-semibold text-foreground">
            Built-in Prompt Overrides
          </legend>
          <p class="text-xs text-subtle-foreground">
            Each box is preloaded with the prompt Manifold ships today. Edit one
            to override it, or clear it to fall back to the built-in text. A
            block left exactly as shown is not stored as an override, so it
            keeps picking up prompt changes in future Manifold releases.
          </p>

          <div
            v-for="group in promptOverrideGroups"
            :key="group.id"
            class="space-y-2 rounded-md border border-border/50 bg-surface-muted/20 p-3"
          >
            <h3 class="text-sm font-semibold text-foreground">
              {{ group.title }}
            </h3>
            <p v-if="group.description" class="text-xs text-subtle-foreground">
              {{ group.description }}
            </p>
            <div
              v-if="
                group.id === 'tool-discovery' && toolDiscoveryOverrideMismatch
              "
              data-discovery-mismatch
              class="rounded border border-warning/40 bg-warning/10 px-3 py-2 text-xs text-warning-foreground"
            >
              One half of this pair is overridden and the other is still the
              built-in text. Both reach the model on the same request, so review
              them together to avoid contradictory guidance.
            </div>
            <div class="grid gap-4 grid-cols-2">
              <div
                v-for="editor in group.editors"
                :key="editor.key"
                class="space-y-1"
                :class="editor.wide ? 'col-span-2' : ''"
              >
                <div class="flex items-center justify-between gap-2">
                  <label
                    :for="editor.id"
                    class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                    >{{ editor.label }}</label
                  >
                  <div class="flex items-center gap-2">
                    <span
                      class="font-mono text-[10px] uppercase tracking-[0.12em]"
                      :class="
                        isPromptCustomized(editor.key)
                          ? 'text-accent'
                          : 'text-faint-foreground'
                      "
                    >
                      {{
                        isPromptCustomized(editor.key)
                          ? "Overridden"
                          : "Built-in default"
                      }}
                    </span>
                    <button
                      type="button"
                      class="rounded border border-border px-2 py-0.5 text-[11px] text-subtle-foreground transition hover:border-accent/40 hover:text-accent disabled:cursor-not-allowed disabled:opacity-40"
                      :disabled="!isPromptCustomized(editor.key)"
                      @click="resetPromptToDefault(editor.key)"
                    >
                      Reset
                    </button>
                  </div>
                </div>
                <textarea
                  :id="editor.id"
                  v-model="agentdSettings[editor.key]"
                  :rows="editor.wide ? 16 : 12"
                  :placeholder="editor.placeholder"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 font-mono text-xs"
                />
                <p v-if="editor.hint" class="text-xs text-subtle-foreground">
                  {{ editor.hint }}
                </p>
              </div>
            </div>
          </div>
        </fieldset>

        <fieldset class="space-y-3">
          <legend class="text-sm font-semibold text-foreground">
            Effective Prompt
          </legend>
          <div class="flex items-center gap-3">
            <button
              type="button"
              data-prompt-preview-toggle
              class="rounded border border-border px-3 py-1 text-xs text-subtle-foreground transition hover:border-accent/40 hover:text-accent"
              @click="togglePromptPreview"
            >
              {{ promptPreviewOpen ? "Hide" : "Show" }} composed prompt
            </button>
            <button
              v-if="promptPreviewOpen"
              type="button"
              class="rounded border border-border px-3 py-1 text-xs text-subtle-foreground transition hover:border-accent/40 hover:text-accent disabled:opacity-40"
              :disabled="promptPreviewLoading"
              @click="loadPromptPreview"
            >
              Refresh
            </button>
            <span class="text-xs text-subtle-foreground">
              Reflects saved configuration, not unsaved edits above.
            </span>
          </div>

          <div v-if="promptPreviewOpen" class="space-y-3">
            <p
              v-if="promptPreviewLoading"
              class="text-xs text-subtle-foreground"
            >
              Composing prompt…
            </p>
            <p v-else-if="promptPreviewError" class="text-xs text-danger">
              {{ promptPreviewError }}
            </p>
            <template v-else-if="promptPreview">
              <!-- Grouped by destination: blocks land in one of two places, and
                   which one decides how reliably the model follows them. A flat
                   chip row hid that distinction. -->
              <div
                v-for="group in promptPreviewGroups"
                :key="group.placement"
                class="space-y-1"
              >
                <div class="flex flex-wrap items-baseline gap-2">
                  <span
                    class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                    >{{ group.title }}</span
                  >
                  <span class="text-[11px] text-subtle-foreground">{{
                    group.subtitle
                  }}</span>
                </div>
                <div class="flex flex-wrap gap-2">
                  <span
                    v-for="block in group.blocks"
                    :key="block.id"
                    class="rounded border px-2 py-0.5 font-mono text-[10px] uppercase tracking-[0.12em]"
                    :class="
                      block.included
                        ? 'border-accent/40 text-accent'
                        : 'border-border/60 text-faint-foreground line-through'
                    "
                    :title="block.note || ''"
                  >
                    {{ block.label
                    }}<template v-if="block.overridden">
                      ·&nbsp;override</template
                    >
                  </span>
                </div>
              </div>
              <p class="text-xs text-subtle-foreground">
                Struck-through blocks are not part of the current composition.
                Hover a block for why.
              </p>

              <div class="space-y-1">
                <div
                  class="flex flex-wrap items-baseline justify-between gap-2"
                >
                  <span
                    class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                    >System prompt</span
                  >
                  <span
                    data-preview-cost
                    class="text-[11px] text-subtle-foreground"
                  >
                    {{ formatChars(promptPreview.systemPromptChars) }} chars,
                    sent once per request ·
                    {{ promptPreview.discoverableTools }} tool(s) searchable by
                    name
                  </span>
                </div>
                <pre
                  data-preview-system
                  class="max-h-96 overflow-auto rounded border border-border/70 bg-surface-muted/60 px-3 py-2 font-mono text-xs whitespace-pre-wrap"
                  >{{ promptPreview.systemPrompt }}</pre
                >
                <p class="text-xs text-subtle-foreground">
                  Loaded tools never appear here — their full definitions travel
                  in the request's tool array, and repeating them would double
                  the cost. The prompt carries only [available_tools], the names
                  reachable through tool_search, which returns each one's
                  description and schema on demand. That block sits last, in its
                  own cache segment, so a changing tool population never
                  invalidates the instructions before it.
                </p>
              </div>

              <div class="space-y-1">
                <div
                  class="flex flex-wrap items-baseline justify-between gap-2"
                >
                  <span
                    class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                    >Appended to each user turn</span
                  >
                  <span
                    data-preview-user-cost
                    class="text-[11px] text-subtle-foreground"
                  >
                    {{ formatChars(promptPreview.userTurnContextChars) }} chars,
                    sent once per message
                  </span>
                </div>
                <pre
                  data-preview-user
                  class="max-h-64 overflow-auto rounded border border-border/70 bg-surface-muted/60 px-3 py-2 font-mono text-xs whitespace-pre-wrap"
                  >{{
                    promptPreview.userTurnContext.trim() ||
                    "(nothing appended with the current settings)"
                  }}</pre
                >
                <p class="text-xs text-subtle-foreground">
                  Only the per-turn procedure rides here, next to the live
                  request, where instructions are followed more reliably than
                  the same text buried in a long preamble. Standing rules and
                  the tool catalog stay in the cached prefix above.
                </p>
              </div>
            </template>
          </div>
        </fieldset>
      </template>

      <!-- Embeddings -->
      <template v-if="activeSection === 'embeddings'">
        <div
          v-if="!agentdSettings.memoryEnabled"
          data-memory-gate
          class="rounded-md border border-border/60 bg-surface-muted/40 p-3 text-sm text-subtle-foreground"
        >
          Embeddings apply only when memory is enabled. Turn on Memory first,
          then configure this single embedding endpoint.
        </div>
        <div v-if="agentdSettings.memoryEnabled" class="space-y-6">
          <fieldset class="space-y-4">
            <legend class="text-sm font-semibold text-foreground">
              Embedding Provider
            </legend>
            <div class="grid gap-4 grid-cols-3">
              <div class="space-y-1 col-span-3">
                <label
                  for="embed-base"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Base URL</label
                >
                <input
                  id="embed-base"
                  type="url"
                  v-model="agentdSettings.embedBaseUrl"
                  placeholder="https://api.openai.com"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1">
                <label
                  for="embed-model"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Model</label
                >
                <input
                  id="embed-model"
                  type="text"
                  v-model="agentdSettings.embedModel"
                  placeholder="text-embedding-3-small"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1">
                <label
                  for="embed-path"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Path</label
                >
                <input
                  id="embed-path"
                  type="text"
                  v-model="agentdSettings.embedPath"
                  placeholder="/v1/embeddings"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1">
                <label
                  for="embed-header"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >API Header</label
                >
                <input
                  id="embed-header"
                  type="text"
                  v-model="agentdSettings.embedApiHeader"
                  placeholder="Authorization"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1 col-span-3">
                <label
                  for="embed-key"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >API Key</label
                >
                <input
                  id="embed-key"
                  type="password"
                  autocomplete="off"
                  v-model="agentdSettings.embedApiKey"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>

              <div class="space-y-1">
                <label
                  for="embed-instruction-mode"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Instruction Mode</label
                >
                <DropdownSelect
                  id="embed-instruction-mode"
                  v-model="agentdSettings.embedInstructionMode"
                  :options="embedInstructionModeDropdownOptions"
                  class="w-full"
                />
              </div>
              <div class="space-y-1">
                <label
                  for="embed-instruction-format"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Instruction Format</label
                >
                <DropdownSelect
                  id="embed-instruction-format"
                  v-model="agentdSettings.embedInstructionFormat"
                  :options="embedInstructionFormatDropdownOptions"
                  class="w-full"
                />
              </div>
              <div class="space-y-1 col-span-3">
                <label
                  for="embed-default-query-instruction"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Default Query Instruction</label
                >
                <textarea
                  id="embed-default-query-instruction"
                  v-model="agentdSettings.embedDefaultQueryInstruction"
                  rows="2"
                  placeholder="Built-in per-surface default"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                ></textarea>
              </div>
              <div class="space-y-1 col-span-3">
                <label
                  for="embed-rag-query-instruction"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >RAG Query Instruction</label
                >
                <textarea
                  id="embed-rag-query-instruction"
                  v-model="agentdSettings.embedRagQueryInstruction"
                  rows="2"
                  placeholder="Given a search query, retrieve relevant passages that answer the query."
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                ></textarea>
              </div>
              <div class="space-y-1 col-span-3">
                <label
                  for="embed-memory-query-instruction"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Evolving Memory Query Instruction</label
                >
                <textarea
                  id="embed-memory-query-instruction"
                  v-model="agentdSettings.embedEvolvingMemoryQueryInstruction"
                  rows="2"
                  placeholder="Given the current task, retrieve past experiences, lessons, and strategies relevant to the current task."
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                ></textarea>
              </div>
              <div class="space-y-1 col-span-3">
                <label
                  for="embed-transit-query-instruction"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Transit Query Instruction</label
                >
                <textarea
                  id="embed-transit-query-instruction"
                  v-model="agentdSettings.embedTransitQueryInstruction"
                  rows="2"
                  placeholder="Given a search query, retrieve relevant stored shared-memory records."
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                ></textarea>
              </div>

              <div class="space-y-1 col-span-3">
                <label
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Additional Headers</label
                >
                <div class="space-y-2">
                  <div
                    v-for="(v, k) in agentdSettings.embedApiHeaders"
                    :key="k"
                    class="flex gap-2"
                  >
                    <div class="w-48 space-y-1">
                      <label class="text-xs text-subtle-foreground"
                        >Header</label
                      >
                      <input
                        type="text"
                        :value="k"
                        readonly
                        class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                      />
                    </div>
                    <div class="flex-1 space-y-1">
                      <label class="text-xs text-subtle-foreground"
                        >Value</label
                      >
                      <input
                        type="text"
                        v-model="agentdSettings.embedApiHeaders[k]"
                        class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                      />
                    </div>
                    <div class="flex items-end">
                      <button
                        type="button"
                        class="rounded border border-danger/40 px-2 py-1 text-xs text-danger-foreground"
                        @click="removeEmbedHeader(k)"
                      >
                        Remove
                      </button>
                    </div>
                  </div>

                  <div class="flex gap-2">
                    <input
                      type="text"
                      v-model="newEmbedHeaderKey"
                      placeholder="Header name (e.g. x-api-key)"
                      class="w-48 rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                    />
                    <input
                      type="text"
                      v-model="newEmbedHeaderValue"
                      placeholder="Value"
                      class="flex-1 rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                    />
                    <button
                      type="button"
                      class="rounded bg-accent px-3 py-2 text-xs font-semibold text-accent-foreground"
                      @click="addEmbedHeader"
                    >
                      Add
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </fieldset>
          <fieldset class="space-y-4">
            <legend class="text-sm font-semibold text-foreground">
              Reranking Provider
            </legend>
            <div class="grid gap-4 grid-cols-3">
              <label class="col-span-3 flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  v-model="agentdSettings.rerankEnabled"
                  class="h-4 w-4 rounded border-border text-accent"
                />
                <span>Enabled</span>
              </label>
              <div class="space-y-1 col-span-3">
                <label
                  for="rerank-base"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Base URL</label
                >
                <input
                  id="rerank-base"
                  type="url"
                  v-model="agentdSettings.rerankBaseUrl"
                  placeholder="http://localhost:8203"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1">
                <label
                  for="rerank-model"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Model</label
                >
                <input
                  id="rerank-model"
                  type="text"
                  v-model="agentdSettings.rerankModel"
                  placeholder="qwen3-reranker-0.6b"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1">
                <label
                  for="rerank-path"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Path</label
                >
                <input
                  id="rerank-path"
                  type="text"
                  v-model="agentdSettings.rerankPath"
                  placeholder="/v1/rerank"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1">
                <label
                  for="rerank-header"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >API Header</label
                >
                <input
                  id="rerank-header"
                  type="text"
                  v-model="agentdSettings.rerankApiHeader"
                  placeholder="Authorization"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1 col-span-3">
                <label
                  for="rerank-key"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >API Key</label
                >
                <input
                  id="rerank-key"
                  type="password"
                  autocomplete="off"
                  v-model="agentdSettings.rerankApiKey"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1 col-span-3">
                <label
                  for="rerank-instruction"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Instruction</label
                >
                <textarea
                  id="rerank-instruction"
                  v-model="agentdSettings.rerankInstruction"
                  rows="2"
                  placeholder="Classify whether the document matches the query topic"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                ></textarea>
              </div>
            </div>
          </fieldset>
        </div>
        <ConfigGroupsForm
          :config="agentdSettings.serverConfig"
          :groups="modelServiceConfigGroups"
          :saving="agentdSaving"
          @save="saveConfigGroup"
        />
      </template>

      <!-- Timeouts & Safety -->
      <template v-if="activeSection === 'timeouts'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Timeouts (seconds)
          </legend>
          <div class="grid gap-4 grid-cols-3">
            <div class="space-y-1">
              <label
                for="timeout-agent"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Agent Run</label
              >
              <input
                id="timeout-agent"
                type="number"
                min="0"
                v-model.number="agentdSettings.agentRunTimeoutSeconds"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="timeout-stream"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Stream</label
              >
              <input
                id="timeout-stream"
                type="number"
                min="0"
                v-model.number="agentdSettings.streamRunTimeoutSeconds"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="timeout-workflow"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Workflow</label
              >
              <input
                id="timeout-workflow"
                type="number"
                min="0"
                v-model.number="agentdSettings.workflowTimeoutSeconds"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
          </div>
        </fieldset>
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Execution Safety
          </legend>
          <div class="grid gap-4 grid-cols-4">
            <div class="space-y-1 col-span-2">
              <label
                for="block-binaries"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Block Binaries</label
              >
              <input
                id="block-binaries"
                type="text"
                v-model="agentdSettings.blockBinaries"
                placeholder="rm,sudo,chown,chmod,dd,mkfs,mount,umount"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="max-command"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Max Command</label
              >
              <input
                id="max-command"
                type="number"
                min="0"
                v-model.number="agentdSettings.maxCommandSeconds"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="truncate-bytes"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Truncate Bytes</label
              >
              <input
                id="truncate-bytes"
                type="number"
                min="0"
                v-model.number="agentdSettings.outputTruncateBytes"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
          </div>
          <div class="mt-5 border-t border-border/50 pt-4">
            <h3 class="text-sm font-semibold text-foreground">Sandbox</h3>
            <p class="mt-1 text-xs text-subtle-foreground">
              Constrain terminal commands and explicitly control network access.
            </p>
            <div class="mt-3 grid gap-4 md:grid-cols-3">
              <label class="flex items-center gap-2 text-sm text-foreground"
                ><input
                  v-model="agentdSettings.sandboxEnabled"
                  type="checkbox"
                  class="h-4 w-4"
                />
                Enable sandbox</label
              >
              <label class="flex items-center gap-2 text-sm text-foreground"
                ><input
                  v-model="agentdSettings.sandboxFailIfUnavailable"
                  type="checkbox"
                  class="h-4 w-4"
                />
                Fail when unavailable</label
              >
              <label class="flex items-center gap-2 text-sm text-foreground"
                ><input
                  v-model="agentdSettings.sandboxNetworkEnabled"
                  type="checkbox"
                  class="h-4 w-4"
                />
                Allow network</label
              >
              <div class="space-y-1 md:col-span-3">
                <label
                  for="sandbox-domains"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Network Domains</label
                >
                <input
                  id="sandbox-domains"
                  :value="
                    agentdSettings.sandboxNetworkAllowedDomains.join(', ')
                  "
                  type="text"
                  placeholder="api.example.com, registry.npmjs.org"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                  @input="
                    agentdSettings.sandboxNetworkAllowedDomains = (
                      $event.target as HTMLInputElement
                    ).value
                      .split(',')
                      .map((value) => value.trim())
                      .filter(Boolean)
                  "
                />
              </div>
              <div class="space-y-1 md:col-span-3">
                <label
                  for="sandbox-read-paths"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Read Paths</label
                >
                <textarea
                  id="sandbox-read-paths"
                  :value="agentdSettings.sandboxReadPaths.join('\n')"
                  rows="3"
                  placeholder="/private/etc/ssl&#10;readonly-cache"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                  @input="
                    agentdSettings.sandboxReadPaths = (
                      $event.target as HTMLTextAreaElement
                    ).value
                      .split('\n')
                      .map((value) => value.trim())
                      .filter(Boolean)
                  "
                ></textarea>
                <p class="text-xs text-subtle-foreground">
                  Extra sandbox-readable paths (one per line). Absolute paths or
                  paths relative to the workspace.
                </p>
              </div>
            </div>
          </div>
          <div class="mt-5 border-t border-border/50 pt-4">
            <h3 class="text-sm font-semibold text-foreground">
              Terminal Capacity
            </h3>
            <div class="mt-3 grid gap-4 md:grid-cols-4">
              <div class="space-y-1">
                <label
                  for="terminal-sessions"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Terminal Sessions</label
                ><input
                  id="terminal-sessions"
                  v-model.number="agentdSettings.maxTerminalSessions"
                  type="number"
                  min="0"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1">
                <label
                  for="terminal-runtime"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Max Runtime (s)</label
                ><input
                  id="terminal-runtime"
                  v-model.number="agentdSettings.maxTerminalRuntimeSeconds"
                  type="number"
                  min="0"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1">
                <label
                  for="terminal-idle"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Idle TTL (s)</label
                ><input
                  id="terminal-idle"
                  v-model.number="agentdSettings.terminalIdleTTLSeconds"
                  type="number"
                  min="0"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <div class="space-y-1">
                <label
                  for="terminal-buffer"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Output Buffer (bytes)</label
                ><input
                  id="terminal-buffer"
                  v-model.number="agentdSettings.terminalOutputBufferBytes"
                  type="number"
                  min="0"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
            </div>
          </div>
        </fieldset>
        <ConfigGroupsForm
          :config="agentdSettings.serverConfig"
          :groups="executionConfigGroups"
          :saving="agentdSaving"
          @save="saveConfigGroup"
        />
      </template>

      <!-- Observability & Logging -->
      <template v-if="activeSection === 'observability'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Telemetry
          </legend>
          <div class="grid gap-4 grid-cols-4">
            <div class="space-y-1 col-span-2">
              <label
                for="otel-endpoint"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >OTLP Endpoint</label
              >
              <input
                id="otel-endpoint"
                type="url"
                v-model="agentdSettings.otelExporterOtlpEndpoint"
                placeholder="http://localhost:4318"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
          </div>
        </fieldset>
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">Logging</legend>
          <div class="grid gap-4 grid-cols-5">
            <div class="space-y-1 col-span-2">
              <label
                for="log-path"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Log Path</label
              >
              <input
                id="log-path"
                type="text"
                v-model="agentdSettings.logPath"
                placeholder="/var/log/agentd.log"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="log-level"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Level</label
              >
              <DropdownSelect
                id="log-level"
                v-model="agentdSettings.logLevel"
                :options="logLevelDropdownOptions"
                class="w-full"
              />
            </div>
            <div class="space-y-1 flex items-center gap-2 col-span-2">
              <input
                id="log-payloads"
                type="checkbox"
                class="h-4 w-4"
                v-model="agentdSettings.logPayloads"
              />
              <label
                for="log-payloads"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Log LLM Payloads</label
              >
            </div>
            <div class="space-y-1 flex items-center gap-2 col-span-2">
              <input
                id="log-raw-prompts"
                type="checkbox"
                class="h-4 w-4"
                v-model="agentdSettings.logRawPrompts"
              />
              <label
                for="log-raw-prompts"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Log Raw LLM Prompts</label
              >
            </div>
          </div>
        </fieldset>
        <ConfigGroupsForm
          :config="agentdSettings.serverConfig"
          :groups="observabilityConfigGroups"
          :saving="agentdSaving"
          @save="saveConfigGroup"
        />
      </template>

      <!-- Web / Search -->
      <template v-if="activeSection === 'web'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Web Search
          </legend>
          <div class="space-y-1">
            <label
              for="web-searxng-url"
              class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
              >SearXNG URL</label
            >
            <input
              id="web-searxng-url"
              type="url"
              v-model="agentdSettings.webSearxngUrl"
              placeholder="http://localhost:8080"
              class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
            />
          </div>
        </fieldset>
      </template>

      <!-- Databases -->
      <template v-if="activeSection === 'databases'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Primary Connection
          </legend>
          <div class="space-y-1">
            <label
              for="database-url"
              class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
              >Primary database DSN</label
            >
            <input
              id="database-url"
              type="text"
              v-model="agentdSettings.databaseUrl"
              class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
            />
            <p class="text-xs text-subtle-foreground">
              Used for the primary store and as the default DSN for search,
              vector, and graph backends unless those override it.
            </p>
          </div>
        </fieldset>
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Search Database
          </legend>
          <div class="grid gap-4 grid-cols-3">
            <div class="space-y-1">
              <label
                for="search-backend"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Backend</label
              >
              <input
                id="search-backend"
                type="text"
                v-model="agentdSettings.searchBackend"
                placeholder="postgres"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="search-dsn"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >DSN</label
              >
              <input
                id="search-dsn"
                type="text"
                v-model="agentdSettings.searchDsn"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="search-index"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Index</label
              >
              <input
                id="search-index"
                type="text"
                v-model="agentdSettings.searchIndex"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
          </div>
        </fieldset>
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Vector Database
          </legend>
          <div class="grid gap-4 grid-cols-5">
            <div class="space-y-1">
              <label
                for="vector-backend"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Backend</label
              >
              <input
                id="vector-backend"
                type="text"
                v-model="agentdSettings.vectorBackend"
                placeholder="postgres"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="vector-dsn"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >DSN</label
              >
              <input
                id="vector-dsn"
                type="text"
                v-model="agentdSettings.vectorDsn"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="vector-index"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Index</label
              >
              <input
                id="vector-index"
                type="text"
                v-model="agentdSettings.vectorIndex"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="vector-dimensions"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Dimensions</label
              >
              <input
                id="vector-dimensions"
                type="number"
                min="0"
                v-model.number="agentdSettings.vectorDimensions"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="vector-metric"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Metric</label
              >
              <DropdownSelect
                id="vector-metric"
                v-model="agentdSettings.vectorMetric"
                :options="vectorMetricDropdownOptions"
                class="w-full"
              />
            </div>
          </div>
        </fieldset>
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Graph Database
          </legend>
          <div class="grid gap-4 grid-cols-2">
            <div class="space-y-1">
              <label
                for="graph-backend"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Backend</label
              >
              <input
                id="graph-backend"
                type="text"
                v-model="agentdSettings.graphBackend"
                placeholder="postgres"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
            <div class="space-y-1">
              <label
                for="graph-dsn"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >DSN</label
              >
              <input
                id="graph-dsn"
                type="text"
                v-model="agentdSettings.graphDsn"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
              />
            </div>
          </div>
        </fieldset>
        <ConfigGroupsForm
          :config="agentdSettings.serverConfig"
          :groups="databaseConfigGroups"
          :saving="agentdSaving"
          @save="saveConfigGroup"
        />
      </template>

      <!-- Archaeology -->
      <template v-if="activeSection === 'archaeology'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Decision archaeology
          </legend>
          <p class="text-xs text-subtle-foreground">
            Configure decision lineage, provenance capture, retrieval, and the
            guardrails around candidate activation.
          </p>
          <ConfigGroupsForm
            :config="agentdSettings.serverConfig"
            :groups="archaeologyConfigGroups"
            :saving="agentdSaving"
            @save="saveConfigGroup"
          />
        </fieldset>
      </template>

      <!-- Runtime & Tools -->
      <template v-if="activeSection === 'runtime'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Runtime and tool configuration
          </legend>
          <ConfigGroupsForm
            :config="agentdSettings.serverConfig"
            :groups="runtimeConfigGroups"
            :saving="agentdSaving"
            @save="saveConfigGroup"
          />
        </fieldset>
      </template>

      <!-- Browser TTS (Supertonic) -->
      <template v-if="activeSection === 'browserTts'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Browser text-to-speech (Supertonic)
          </legend>
          <p class="text-xs text-subtle-foreground">
            Supertonic runs entirely in the browser via ONNX Runtime Web (WebGPU
            with WASM fallback). Models download automatically the first time
            TTS is enabled. Custom voices are Voice Builder JSON exports
            (style_ttl + style_dp) — on-device cloning is not available in the
            open WebGPU path.
          </p>
          <div
            class="rounded-md border border-border/70 bg-surface-muted/40 p-3 text-xs text-subtle-foreground"
          >
            Engine status:
            <span class="font-medium text-foreground">{{
              ttsStatusLabel
            }}</span>
          </div>
          <label class="inline-flex items-center gap-2">
            <input
              id="tts-default-enabled"
              type="checkbox"
              class="h-4 w-4"
              v-model="ttsDefaultEnabled"
            />
            <span class="text-sm text-foreground"
              >Enable TTS by default for new conversations</span
            >
          </label>
          <div class="grid gap-4 grid-cols-2">
            <div class="space-y-1">
              <label
                for="tts-voice"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Voice</label
              >
              <DropdownSelect
                id="tts-voice"
                v-model="ttsVoiceId"
                :options="ttsVoiceOptions"
                size="sm"
                class="w-full"
                aria-label="TTS voice"
              />
            </div>
            <div class="space-y-1">
              <label
                for="tts-lang"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Language</label
              >
              <DropdownSelect
                id="tts-lang"
                v-model="ttsLanguage"
                :options="ttsLanguageOptions"
                size="sm"
                class="w-full"
                aria-label="TTS language"
              />
            </div>
            <div class="space-y-1">
              <label
                for="tts-steps"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Denoising steps</label
              >
              <input
                id="tts-steps"
                type="number"
                min="1"
                max="20"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                v-model.number="ttsTotalSteps"
              />
              <p class="text-xs text-subtle-foreground">
                Higher quality with more steps (slower). Default 5.
              </p>
            </div>
            <div class="space-y-1">
              <label
                for="tts-speed"
                class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                >Speed</label
              >
              <input
                id="tts-speed"
                type="number"
                min="0.7"
                max="1.6"
                step="0.01"
                class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                v-model.number="ttsSpeed"
              />
              <p class="text-xs text-subtle-foreground">
                Recommended 0.9–1.5 (default 1.05).
              </p>
            </div>
          </div>
          <div class="space-y-2">
            <h3 class="text-sm font-medium text-foreground">
              Import custom voice (Voice Builder JSON)
            </h3>
            <p class="text-xs text-subtle-foreground">
              Export a voice from Supertone Voice Builder and import the JSON
              here. Native browser voice cloning is not part of the open
              Supertonic WebGPU package.
            </p>
            <div class="grid gap-3 grid-cols-[1fr_auto] items-end">
              <div class="space-y-1">
                <label
                  for="tts-custom-name"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Display name</label
                >
                <input
                  id="tts-custom-name"
                  type="text"
                  v-model="ttsCustomVoiceName"
                  placeholder="My voice"
                  class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
                />
              </div>
              <label
                class="inline-flex cursor-pointer items-center justify-center rounded bg-accent px-3 py-2 text-xs font-semibold text-accent-foreground hover:bg-accent/90"
              >
                Choose JSON
                <input
                  type="file"
                  accept="application/json,.json"
                  class="hidden"
                  @change="onTtsCustomVoiceFile"
                />
              </label>
            </div>
            <p
              v-if="ttsCustomVoiceError"
              class="text-xs text-danger-foreground"
            >
              {{ ttsCustomVoiceError }}
            </p>
            <p
              v-if="ttsCustomVoiceSuccess"
              class="text-xs text-accent-foreground"
            >
              {{ ttsCustomVoiceSuccess }}
            </p>
            <div v-if="ttsCustomVoices.length" class="space-y-2">
              <div
                v-for="voice in ttsCustomVoices"
                :key="voice.id"
                class="flex items-center justify-between gap-3 rounded border border-border/70 bg-surface-muted/50 px-3 py-2"
              >
                <div class="min-w-0">
                  <p class="truncate text-sm text-foreground">
                    {{ voice.name }}
                  </p>
                  <p class="truncate text-[11px] text-subtle-foreground">
                    {{ voice.id }}
                  </p>
                </div>
                <button
                  type="button"
                  class="rounded border border-danger/50 px-2 py-1 text-xs text-danger-foreground hover:bg-danger/10"
                  @click="removeTtsCustomVoice(voice.id)"
                >
                  Remove
                </button>
              </div>
            </div>
          </div>
          <div class="flex flex-wrap gap-2">
            <button
              type="button"
              class="rounded bg-accent px-3 py-2 text-xs font-semibold text-accent-foreground hover:bg-accent/90 disabled:opacity-60"
              :disabled="ttsBusy"
              @click="bootstrapTtsEngine"
            >
              {{ ttsBusy ? "Bootstrapping…" : "Download / bootstrap model" }}
            </button>
            <button
              type="button"
              class="rounded border border-border/70 px-3 py-2 text-xs font-semibold hover:border-border"
              @click="saveTtsSettings"
            >
              Save browser TTS settings
            </button>
          </div>
        </fieldset>
      </template>

      <!-- Integrations -->
      <template v-if="activeSection === 'integrations'">
        <fieldset class="space-y-4">
          <legend class="text-sm font-semibold text-foreground">
            Integration configuration
          </legend>
          <ConfigGroupsForm
            :config="agentdSettings.serverConfig"
            :groups="integrationConfigGroups"
            :saving="agentdSaving"
            @save="saveConfigGroup"
          />
        </fieldset>
      </template>

      <!-- MCP Servers -->
      <template v-if="activeSection === 'mcp'">
        <div
          v-if="mcpOAuthStatus"
          class="rounded border border-border/70 bg-surface-muted/50 px-3 py-2 text-sm text-subtle-foreground"
        >
          {{ mcpOAuthStatus }}
        </div>
        <MCPServersPanel ref="mcpPanel" @connect="connectServer" />
      </template>
    </form>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import {
  fetchAgentdSettings,
  fetchProviderOAuthAccounts,
  fetchPromptPreview,
  signOutProviderOAuth,
  startProviderOAuth,
  type ProviderAccountStatus,
  updateAgentdSettings,
  type AgentdSettings,
  type PromptDefaults,
  type PromptPreview,
} from "@/api/client";
import {
  listMCPServers,
  createMCPServer,
  deleteMCPServer,
  startMCPOAuth,
} from "@/api/mcp";
import type { MCPServer, CreateMCPServerRequest } from "@/types/mcp";
import {
  connectDesktopMCPOAuth,
  openDesktopMCPOAuthURL,
  type DesktopMCPOAuthRuntime,
} from "@/lib/desktopMCPOAuth";
import {
  desktopNotificationState,
  disableDesktopNotifications,
  enableDesktopNotifications,
  type DesktopNotificationState,
} from "@/lib/desktopNotifications";
import { availableLanguages } from "@/lib/tts/supertonic/constants";
import { useTtsStore } from "@/stores/tts";
import DropdownSelect from "@/components/DropdownSelect.vue";
import MCPServersPanel from "@/components/settings/MCPServersPanel.vue";
import ConfigGroupsForm, {
  type ConfigGroup,
} from "@/components/settings/ConfigGroupsForm.vue";
import { useThemeStore } from "@/stores/theme";
import type { ThemeChoice } from "@/theme/themes";
import { alertDialog } from "@/lib/dialogs";

const themeStore = useThemeStore();
const appHost =
  typeof document !== "undefined" &&
  document.documentElement.dataset.host === "desktop"
    ? "desktop"
    : "web";
let disconnectDesktopMCPOAuth: (() => void) | undefined;

const selectedThemeId = computed<ThemeChoice>({
  get: () => themeStore.selection,
  set: (value) => {
    themeStore.setTheme(value);
  },
});

const themeDropdownOptions = computed(() =>
  themeStore.options.map((option) => ({
    id: option.id,
    label: option.label,
    description: option.description,
    value: option.id,
  })),
);

const apiUrl = ref("");
const providerAccounts = ref<ProviderAccountStatus[]>([]);
const providerAccountStatus = ref("");
const desktopNotificationsState = ref<DesktopNotificationState>("unavailable");
const desktopNotificationBusy = ref(false);
const desktopNotificationError = ref("");

const desktopNotificationStatusLabel = computed(() => {
  switch (desktopNotificationsState.value) {
    case "enabled":
      return "On";
    case "off":
      return "Off";
    case "denied":
      return "Permission needed";
    default:
      return "Unavailable";
  }
});

const desktopNotificationStatusDescription = computed(() => {
  switch (desktopNotificationsState.value) {
    case "enabled":
      return "Manifold will let you know when a background chat response is ready.";
    case "off":
      return "Notifications are off. Enabling them will show the macOS permission prompt.";
    case "denied":
      return "Notification access is disabled. You may need to allow Manifold in System Settings.";
    default:
      return "Native notifications are not available in this build.";
  }
});

const desktopNotificationButtonLabel = computed(() => {
  if (desktopNotificationBusy.value) return "Working…";
  if (desktopNotificationsState.value === "enabled") return "Turn Off";
  if (desktopNotificationsState.value === "denied") return "Try Again";
  return "Enable";
});

async function loadDesktopNotificationState() {
  if (appHost !== "desktop") return;
  desktopNotificationError.value = "";
  try {
    desktopNotificationsState.value = await desktopNotificationState({
      host: appHost,
    });
  } catch (error) {
    desktopNotificationsState.value = "unavailable";
    desktopNotificationError.value =
      error instanceof Error
        ? error.message
        : "Unable to read notification settings.";
  }
}

async function toggleDesktopNotifications() {
  if (desktopNotificationBusy.value) return;
  desktopNotificationError.value = "";
  if (desktopNotificationsState.value === "enabled") {
    disableDesktopNotifications();
    desktopNotificationsState.value = "off";
    return;
  }

  desktopNotificationBusy.value = true;
  try {
    desktopNotificationsState.value = await enableDesktopNotifications({
      host: appHost,
    });
  } catch (error) {
    desktopNotificationError.value =
      error instanceof Error
        ? error.message
        : "Unable to request notification permission.";
  } finally {
    desktopNotificationBusy.value = false;
  }
}

const STORAGE_KEY = "agentd.ui.settings";

const ttsStore = useTtsStore();
const ttsDefaultEnabled = computed({
  get: () => ttsStore.settings.defaultEnabled,
  set: (v: boolean) => ttsStore.patchSettings({ defaultEnabled: Boolean(v) }),
});
const ttsVoiceId = computed({
  get: () => ttsStore.settings.voiceId,
  set: (v: string) => ttsStore.patchSettings({ voiceId: String(v || "M1") }),
});
const ttsLanguage = computed({
  get: () => ttsStore.settings.language,
  set: (v: string) => ttsStore.patchSettings({ language: String(v || "en") }),
});
const ttsTotalSteps = computed({
  get: () => ttsStore.settings.totalSteps,
  set: (v: number) => ttsStore.patchSettings({ totalSteps: Number(v) || 5 }),
});
const ttsSpeed = computed({
  get: () => ttsStore.settings.speed,
  set: (v: number) => ttsStore.patchSettings({ speed: Number(v) || 1.05 }),
});
const ttsVoiceOptions = computed(() => ttsStore.voiceOptions);
const ttsLanguageOptions = computed(() =>
  availableLanguages.map((code) => ({
    id: code,
    label: code,
    value: code,
  })),
);
const ttsStatusLabel = computed(() => ttsStore.statusLabel);
const ttsBusy = computed(
  () =>
    ttsStore.engineStatus === "downloading" ||
    ttsStore.engineStatus === "loading",
);
const ttsCustomVoices = computed(() => ttsStore.settings.customVoices);
const ttsCustomVoiceName = ref("");
const ttsCustomVoiceError = ref("");
const ttsCustomVoiceSuccess = ref("");

async function bootstrapTtsEngine() {
  ttsCustomVoiceError.value = "";
  try {
    await ttsStore.ensureEngine();
    ttsCustomVoiceSuccess.value = "Supertonic model ready.";
  } catch (error) {
    ttsCustomVoiceError.value =
      error instanceof Error ? error.message : String(error);
  }
}

function saveTtsSettings() {
  // Settings patchers already persist; this is a convenience affordance.
  ttsStore.patchSettings({});
  ttsCustomVoiceSuccess.value = "Browser TTS settings saved.";
}

async function onTtsCustomVoiceFile(event: Event) {
  const input = event.target as HTMLInputElement | null;
  const file = input?.files?.[0];
  ttsCustomVoiceError.value = "";
  ttsCustomVoiceSuccess.value = "";
  if (!file) return;
  try {
    const textContent = await file.text();
    const parsed = JSON.parse(textContent);
    const name =
      ttsCustomVoiceName.value.trim() || file.name.replace(/\.json$/i, "");
    ttsStore.importCustomVoice(name, parsed);
    ttsCustomVoiceName.value = "";
    ttsCustomVoiceSuccess.value = `Imported voice "${name}".`;
  } catch (error) {
    ttsCustomVoiceError.value =
      error instanceof Error ? error.message : String(error);
  } finally {
    if (input) input.value = "";
  }
}

function removeTtsCustomVoice(id: string) {
  ttsStore.removeCustomVoice(id);
}

type Settings = {
  apiUrl: string;
};

const defaultAgentdSettings: AgentdSettings = {
  serverConfig: {},
  configSource: "",
  configPatch: {},
  llmProvider: "openai",
  llmApiKey: "",
  llmModel: "",
  llmBaseUrl: "",
  memoryEnabled: false,
  lexMinifyEnabled: false,
  lexMinifyLevel: 0,
  lexMinifyZones: 0,
  lexMinifyCurrentRequestMaxLevel: 0,
  openaiSummaryModel: "",
  openaiSummaryUrl: "",
  summaryProvider: "",
  summaryModel: "",
  summaryUrl: "",
  summaryEnabled: false,
  summaryContextWindowTokens: 32000,
  summaryPlainTextContextWindowTokens: 0,
  summaryReserveBufferTokens: 25000,
  summaryMinKeepLastMessages: 4,
  summaryMaxKeepLastMessages: 12,
  summaryMaxSummaryChunkTokens: 4096,
  summaryCallTimeoutSeconds: 120,
  summaryTokenBudget: 7000,
  requestInfoEnabled: true,
  promptBaseSystem: "",
  promptMemoryInstructions: "",
  promptToolDiscoveryInstructions: "",
  promptToolDiscoveryDirective: "",
  promptSkillDiscoveryInstructions: "",
  promptDefaults: {
    baseSystem: "",
    memoryInstructions: "",
    toolDiscoveryInstructions: "",
    toolDiscoveryDirective: "",
    skillDiscoveryInstructions: "",
  },
  embedBaseUrl: "https://api.openai.com",
  embedModel: "text-embedding-3-small",
  embedApiKey: "",
  embedApiHeader: "Authorization",
  embedApiHeaders: {},
  embedPath: "/v1/embeddings",
  embedInstructionMode: "auto",
  embedInstructionFormat: "qwen",
  embedDefaultQueryInstruction: "",
  embedRagQueryInstruction: "",
  embedEvolvingMemoryQueryInstruction: "",
  embedTransitQueryInstruction: "",
  rerankEnabled: false,
  rerankBaseUrl: "http://localhost:8203",
  rerankModel: "qwen3-reranker-0.6b",
  rerankInstruction: "Classify whether the document matches the query topic",
  rerankApiKey: "",
  rerankApiHeader: "Authorization",
  rerankApiHeaders: {},
  rerankPath: "/v1/rerank",
  agentRunTimeoutSeconds: 0,
  streamRunTimeoutSeconds: 0,
  workflowTimeoutSeconds: 0,
  blockBinaries: "rm,sudo,chown,chmod,dd,mkfs,mount,umount",
  sandboxEnabled: null,
  sandboxFailIfUnavailable: null,
  sandboxReadPaths: [],
  sandboxNetworkEnabled: null,
  sandboxNetworkAllowedDomains: [],
  maxCommandSeconds: 30,
  outputTruncateBytes: 131072,
  maxTerminalSessions: 0,
  maxTerminalRuntimeSeconds: 0,
  terminalIdleTTLSeconds: 0,
  terminalOutputBufferBytes: 0,
  otelServiceName: "manifold",
  serviceVersion: "0.1.0",
  environment: "dev",
  otelExporterOtlpEndpoint: "http://localhost:4318",
  logPath: "",
  logLevel: "info",
  logPayloads: true,
  logRawPrompts: false,
  webSearxngUrl: "http://localhost:8080",
  databaseUrl: "",
  searchBackend: "postgres",
  searchDsn: "",
  searchIndex: "",
  vectorBackend: "postgres",
  vectorDsn: "",
  vectorIndex: "",
  vectorDimensions: 1536,
  vectorMetric: "cosine",
  graphBackend: "postgres",
  graphDsn: "",
};

const agentdSettings = ref<AgentdSettings>({ ...defaultAgentdSettings });
const agentdLoading = ref(false);
const agentdSaving = ref(false);
const agentdLoadError = ref("");
const agentdSaveError = ref("");
const agentdSuccess = ref("");

// Helpers for embedding headers UI
const newEmbedHeaderKey = ref("");
const newEmbedHeaderValue = ref("");
function addEmbedHeader() {
  const k = newEmbedHeaderKey.value.trim();
  if (!k) return;
  agentdSettings.value.embedApiHeaders = {
    ...agentdSettings.value.embedApiHeaders,
    [k]: newEmbedHeaderValue.value,
  };
  newEmbedHeaderKey.value = "";
  newEmbedHeaderValue.value = "";
}
function removeEmbedHeader(key: string) {
  const h = { ...agentdSettings.value.embedApiHeaders };
  delete h[key];
  agentdSettings.value.embedApiHeaders = h;
}

const logLevelOptions = ["trace", "debug", "info", "warn", "error"];
const vectorMetricOptions = ["cosine", "dot", "euclidean"];
const embedInstructionModeOptions = ["auto", "enabled", "disabled"];
const embedInstructionFormatOptions = ["qwen"];

const logLevelDropdownOptions = logLevelOptions.map((level) => ({
  id: level,
  label: level,
  value: level,
}));
const vectorMetricDropdownOptions = vectorMetricOptions.map((metric) => ({
  id: metric,
  label: metric,
  value: metric,
}));
const embedInstructionModeDropdownOptions = embedInstructionModeOptions.map(
  (mode) => ({
    id: mode,
    label: mode,
    value: mode,
  }),
);
const embedInstructionFormatDropdownOptions = embedInstructionFormatOptions.map(
  (format) => ({
    id: format,
    label: format,
    value: format,
  }),
);

type NumericSettingKey =
  | "summaryContextWindowTokens"
  | "summaryPlainTextContextWindowTokens"
  | "summaryReserveBufferTokens"
  | "summaryMinKeepLastMessages"
  | "summaryMaxKeepLastMessages"
  | "summaryMaxSummaryChunkTokens"
  | "summaryCallTimeoutSeconds"
  | "summaryTokenBudget"
  | "agentRunTimeoutSeconds"
  | "streamRunTimeoutSeconds"
  | "workflowTimeoutSeconds"
  | "maxCommandSeconds"
  | "outputTruncateBytes"
  | "maxTerminalSessions"
  | "maxTerminalRuntimeSeconds"
  | "terminalIdleTTLSeconds"
  | "terminalOutputBufferBytes"
  | "vectorDimensions"
  | "lexMinifyLevel"
  | "lexMinifyZones"
  | "lexMinifyCurrentRequestMaxLevel";

type BooleanSettingKey =
  | "summaryEnabled"
  | "requestInfoEnabled"
  | "memoryEnabled"
  | "rerankEnabled"
  | "logPayloads"
  | "logRawPrompts"
  | "lexMinifyEnabled";

const numericSettingKeys: NumericSettingKey[] = [
  "summaryContextWindowTokens",
  "summaryPlainTextContextWindowTokens",
  "summaryReserveBufferTokens",
  "summaryMinKeepLastMessages",
  "summaryMaxKeepLastMessages",
  "summaryMaxSummaryChunkTokens",
  "summaryCallTimeoutSeconds",
  "summaryTokenBudget",
  "agentRunTimeoutSeconds",
  "streamRunTimeoutSeconds",
  "workflowTimeoutSeconds",
  "maxCommandSeconds",
  "outputTruncateBytes",
  "maxTerminalSessions",
  "maxTerminalRuntimeSeconds",
  "terminalIdleTTLSeconds",
  "terminalOutputBufferBytes",
  "vectorDimensions",
  "lexMinifyLevel",
  "lexMinifyZones",
  "lexMinifyCurrentRequestMaxLevel",
];
const booleanSettingKeys: BooleanSettingKey[] = [
  "summaryEnabled",
  "requestInfoEnabled",
  "memoryEnabled",
  "rerankEnabled",
  "logPayloads",
  "logRawPrompts",
  "lexMinifyEnabled",
];

function toNumber(value: unknown, fallback: number): number {
  if (typeof value === "number" && Number.isFinite(value)) {
    return value;
  }
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function toBoolean(value: unknown, fallback: boolean): boolean {
  if (typeof value === "boolean") {
    return value;
  }
  if (typeof value === "string") {
    const trimmed = value.trim().toLowerCase();
    if (trimmed === "true" || trimmed === "1" || trimmed === "yes") {
      return true;
    }
    if (trimmed === "false" || trimmed === "0" || trimmed === "no") {
      return false;
    }
  }
  return fallback;
}

// Each overridable prompt block and the server-supplied default behind it. The
// textareas are seeded with the default text so an operator can read what the
// agent actually runs before deciding to change it; the server treats a value
// equal to its default as "no override", so an untouched form stays on the
// built-in prompt and keeps tracking future releases.
const promptOverrideFields = [
  { key: "promptBaseSystem", builtin: "baseSystem" },
  { key: "promptMemoryInstructions", builtin: "memoryInstructions" },
  {
    key: "promptToolDiscoveryInstructions",
    builtin: "toolDiscoveryInstructions",
  },
  { key: "promptToolDiscoveryDirective", builtin: "toolDiscoveryDirective" },
  {
    key: "promptSkillDiscoveryInstructions",
    builtin: "skillDiscoveryInstructions",
  },
] as const satisfies ReadonlyArray<{
  key: keyof AgentdSettings;
  builtin: keyof PromptDefaults;
}>;

type PromptOverrideKey = (typeof promptOverrideFields)[number]["key"];

type PromptOverrideEditor = {
  key: PromptOverrideKey;
  id: string;
  label: string;
  placeholder: string;
  hint?: string;
  wide: boolean;
};

// Grouped rather than listed flat: the two tool-discovery blocks are gated by
// the same switch and always ship together, so overriding one without the other
// is how contradictory guidance gets into a single request.
const promptOverrideGroups: Array<{
  id: string;
  title: string;
  description?: string;
  editors: PromptOverrideEditor[];
}> = [
  {
    id: "base",
    title: "Base system prompt",
    editors: [
      {
        key: "promptBaseSystem",
        id: "prompt-base-system",
        label: "Base System",
        placeholder: "Leave empty to use the built-in base system prompt.",
        hint: "{{workdir}} is replaced with the locked working directory when the prompt is rendered.",
        wide: true,
      },
    ],
  },
  {
    id: "memory",
    title: "Memory",
    description: "Included only while memory is enabled.",
    editors: [
      {
        key: "promptMemoryInstructions",
        id: "prompt-memory",
        label: "Memory Instructions",
        placeholder: "Leave empty to use the built-in [memory] block.",
        wide: true,
      },
    ],
  },
  {
    id: "tool-discovery",
    title: "Tool discovery",
    description:
      "These two ship as a pair — both are active whenever tools are enabled. The system block explains how tool_search works and points at the generated [available_tools] list of searchable tool names; loaded tools need no mention because their full definitions travel in the request's tool array. The directive rides on each user turn, where instructions next to the live request are followed more reliably. Edit them together, and keep referring to [available_tools] if you rewrite the system half.",
    editors: [
      {
        key: "promptToolDiscoveryInstructions",
        id: "prompt-tool-discovery",
        label: "Instructions (system prompt)",
        placeholder: "Leave empty to use the built-in [tool_discovery] block.",
        wide: false,
      },
      {
        key: "promptToolDiscoveryDirective",
        id: "prompt-tool-discovery-directive",
        label: "Directive (user turn)",
        placeholder:
          "Leave empty to use the built-in [tool_discovery_directive] block.",
        wide: false,
      },
    ],
  },
  {
    id: "skill-discovery",
    title: "Skill discovery",
    description: "Added per run when a checked-out project contains skills.",
    editors: [
      {
        key: "promptSkillDiscoveryInstructions",
        id: "prompt-skill-discovery",
        label: "Skill Discovery Instructions",
        placeholder: "Leave empty to use the built-in [skill_discovery] block.",
        wide: true,
      },
    ],
  },
];

// True when exactly one half of the tool-discovery pair carries an override, so
// the UI can warn before the two blocks start contradicting each other.
const toolDiscoveryOverrideMismatch = computed(() => {
  const system = isPromptCustomized("promptToolDiscoveryInstructions");
  const directive = isPromptCustomized("promptToolDiscoveryDirective");
  return system !== directive;
});

function seedPromptOverrideDefaults(settings: AgentdSettings): void {
  for (const field of promptOverrideFields) {
    const builtin = settings.promptDefaults?.[field.builtin] ?? "";
    if (!builtin) continue;
    if (String(settings[field.key] ?? "").trim() === "") {
      (settings[field.key] as string) = builtin;
    }
  }
}

function promptDefaultFor(key: PromptOverrideKey): string {
  const field = promptOverrideFields.find((entry) => entry.key === key);
  if (!field) return "";
  return agentdSettings.value.promptDefaults?.[field.builtin] ?? "";
}

function isPromptCustomized(key: PromptOverrideKey): boolean {
  const builtin = promptDefaultFor(key);
  if (!builtin) return false;
  return String(agentdSettings.value[key] ?? "").trim() !== builtin.trim();
}

function resetPromptToDefault(key: PromptOverrideKey): void {
  (agentdSettings.value[key] as string) = promptDefaultFor(key);
}

// The composed prompt reflects saved configuration, not the unsaved form: the
// blocks are conditional and order-dependent, and only the server knows the
// layering. Loaded on demand so opening Settings does not pay for it.
const promptPreview = ref<PromptPreview | null>(null);
const promptPreviewLoading = ref(false);
const promptPreviewError = ref("");
const promptPreviewOpen = ref(false);

async function loadPromptPreview() {
  promptPreviewLoading.value = true;
  promptPreviewError.value = "";
  try {
    promptPreview.value = await fetchPromptPreview();
  } catch (error: any) {
    promptPreviewError.value =
      error?.response?.data?.error ?? "Unable to load the composed prompt";
    promptPreview.value = null;
  } finally {
    promptPreviewLoading.value = false;
  }
}

async function togglePromptPreview() {
  promptPreviewOpen.value = !promptPreviewOpen.value;
  if (promptPreviewOpen.value && !promptPreview.value) {
    await loadPromptPreview();
  }
}

// Blocks reach the model in one of two places, and the placement is the reason
// the pair exists rather than an implementation detail: a rule next to the live
// request is followed more reliably than the same rule in a long preamble.
const promptPreviewPlacements = [
  {
    placement: "system",
    title: "System prompt",
    subtitle: "Standing rules, sent once per request.",
  },
  {
    placement: "user",
    title: "Each user turn",
    subtitle: "Per-turn procedure, sent alongside every message.",
  },
] as const;

const promptPreviewGroups = computed(() =>
  promptPreviewPlacements
    .map((group) => ({
      ...group,
      blocks: (promptPreview.value?.blocks ?? []).filter(
        (block) => block.placement === group.placement,
      ),
    }))
    .filter((group) => group.blocks.length > 0),
);

function formatChars(count: number): string {
  return new Intl.NumberFormat().format(count ?? 0);
}

function normalizeAgentdSettings(
  input?: Partial<AgentdSettings>,
): AgentdSettings {
  const merged = {
    ...defaultAgentdSettings,
    ...(input ?? {}),
  } as AgentdSettings & {
    summaryThreshold?: unknown;
    summaryKeepLast?: unknown;
    commandRules?: unknown;
  };
  delete merged.summaryThreshold;
  delete merged.summaryKeepLast;
  delete merged.commandRules;
  for (const key of numericSettingKeys) {
    merged[key] = toNumber(input?.[key], defaultAgentdSettings[key]);
  }
  for (const key of booleanSettingKeys) {
    merged[key] = toBoolean(input?.[key], defaultAgentdSettings[key]);
  }
  merged.sandboxReadPaths = normalizeStringList(
    input?.sandboxReadPaths,
    defaultAgentdSettings.sandboxReadPaths,
  );
  merged.sandboxNetworkAllowedDomains = normalizeStringList(
    input?.sandboxNetworkAllowedDomains,
    defaultAgentdSettings.sandboxNetworkAllowedDomains,
  );
  merged.promptDefaults = {
    ...defaultAgentdSettings.promptDefaults,
    ...(input?.promptDefaults ?? {}),
  };
  seedPromptOverrideDefaults(merged);
  merged.summaryTokenBudget = effectiveSummaryTokenBudget(merged);
  return merged;
}

function normalizeStringList(value: unknown, fallback: string[] = []): string[] {
  if (!Array.isArray(value)) return [...fallback];
  return value.map((entry) => String(entry ?? '').trim()).filter(Boolean);
}

function effectiveSummaryTokenBudget(
  settings: Pick<
    AgentdSettings,
    "summaryContextWindowTokens" | "summaryReserveBufferTokens"
  >,
): number {
  const contextWindow = Math.max(
    0,
    toNumber(settings.summaryContextWindowTokens, 0),
  );
  const reserveTokens = Math.max(
    0,
    toNumber(settings.summaryReserveBufferTokens, 0),
  );
  if (contextWindow <= 0) return 0;
  const budget = contextWindow - reserveTokens;
  return budget > 0 ? budget : Math.floor(contextWindow / 2);
}

const summaryTokenBudgetLabel = computed(() => {
  const budget = effectiveSummaryTokenBudget(agentdSettings.value);
  return budget > 0 ? budget.toLocaleString() : "Derived";
});

async function loadAgentdSettings() {
  agentdLoading.value = true;
  agentdLoadError.value = "";
  try {
    const data = await fetchAgentdSettings();
    agentdSettings.value = normalizeAgentdSettings(data);
  } catch (error: any) {
    console.warn("Failed to load agentd settings", error);
    agentdLoadError.value =
      error?.response?.data ?? "Unable to load agent configuration";
    agentdSettings.value = normalizeAgentdSettings(agentdSettings.value);
  } finally {
    agentdLoading.value = false;
  }
}

async function saveConfigGroup(group: string, value: unknown) {
  if (agentdSaving.value) return;
  agentdSaving.value = true;
  agentdSaveError.value = "";
  try {
    // Send only the patch: spreading the focused settings made the server read
    // the request as a focused save and drop the group edit.
    const saved = await updateAgentdSettings({
      configPatch: { [group]: value },
    } as Partial<AgentdSettings> as AgentdSettings);
    agentdSettings.value = normalizeAgentdSettings(saved);
    agentdSuccess.value = `${group} saved. Restart required.`;
  } catch (error: any) {
    agentdSaveError.value =
      error?.response?.data?.error ?? `Unable to save ${group}`;
  } finally {
    agentdSaving.value = false;
  }
}

async function saveAgentdSettings() {
  if (agentdSaving.value) {
    return;
  }
  agentdSaving.value = true;
  agentdSaveError.value = "";
  agentdSuccess.value = "";
  try {
    const payload = normalizeAgentdSettings(agentdSettings.value);
    const saved = await updateAgentdSettings(payload);
    // Some servers respond to PUT with 204 No Content. In that case, `saved` will
    // be undefined/empty and we were previously resetting the form back to defaults.
    // Prefer the server echo when present; otherwise reload from GET, and finally
    // fall back to the payload the user submitted so the UI reflects their choices.
    const looksLikeSettings =
      saved &&
      typeof saved === "object" &&
      "openaiSummaryModel" in (saved as any);
    if (looksLikeSettings) {
      agentdSettings.value = normalizeAgentdSettings(
        saved as Partial<AgentdSettings>,
      );
    } else {
      try {
        await loadAgentdSettings();
      } catch {
        agentdSettings.value = normalizeAgentdSettings(payload);
      }
    }
    agentdSuccess.value = "Saved";
    window.setTimeout(() => {
      agentdSuccess.value = "";
    }, 3000);
  } catch (error: any) {
    console.error("Failed to save agentd settings", error);
    const status = error?.response?.status;
    if (
      error?.code === "READ_ONLY" ||
      status === 405 ||
      status === 404 ||
      status === 501
    ) {
      // Backend does not expose a write endpoint for agentd config.
      // Keep the current UI values and show a clear message.
      agentdSaveError.value =
        "Configuration is read-only on this server. Update config.yaml / environment and restart agentd.";
    } else {
      agentdSaveError.value = error?.response?.data ?? "Save failed";
    }
  } finally {
    agentdSaving.value = false;
  }
}

// MCP Management
const mcpOAuthStatus = ref("");
// Template ref so OAuth completion can refresh the panel that owns the list.
const mcpPanel = ref<{ refresh: () => Promise<void> } | null>(null);
async function connectServer(server: MCPServer) {
  if (!server.url) return;
  try {
    mcpOAuthStatus.value = "";
    const res = await startMCPOAuth(server.id, server.url);
    if (res.redirectUrl) {
      const runtime = (window as Window & { runtime?: DesktopMCPOAuthRuntime })
        .runtime;
      if (
        openDesktopMCPOAuthURL(res.redirectUrl, {
          host: appHost,
          runtime,
        })
      ) {
        mcpOAuthStatus.value =
          "Complete authorization in your browser. This page will update automatically.";
      } else {
        window.open(res.redirectUrl, "mcp_oauth", "width=600,height=700");
      }
    }
  } catch (e: any) {
    await alertDialog(
      "Failed to start OAuth: " + (e.response?.data || e.message),
    );
  }
}

function handleMessage(event: MessageEvent) {
  if (
    event.origin === window.location.origin &&
    event.data?.type === "mcp-oauth-success"
  ) {
    mcpOAuthStatus.value = "MCP authorization complete.";
    void mcpPanel.value?.refresh();
  }
}

function handleDesktopMCPOAuthCompleted() {
  mcpOAuthStatus.value = "MCP authorization complete.";
  void mcpPanel.value?.refresh();
}

// theme selection UI removed; theme controlled via header toggle

// Sections (sidebar navigation)
type SectionKey =
  | "general"
  | "llm"
  | "memory"
  | "archaeology"
  | "summarization"
  | "lexminify"
  | "prompts"
  | "embeddings"
  | "timeouts"
  | "observability"
  | "web"
  | "databases"
  | "runtime"
  | "integrations"
  | "browserTts"
  | "mcp";
const sections: { key: SectionKey; label: string }[] = [
  { key: "general", label: "General" },
  { key: "llm", label: "Primary LLM" },
  { key: "memory", label: "Memory" },
  { key: "archaeology", label: "Archaeology" },
  { key: "summarization", label: "Summarization" },
  { key: "lexminify", label: "Lex Minify" },
  { key: "prompts", label: "Prompts" },
  { key: "embeddings", label: "Embeddings" },
  { key: "timeouts", label: "Timeouts & Safety" },
  { key: "observability", label: "Observability & Logging" },
  { key: "web", label: "Search & Web" },
  { key: "databases", label: "Databases" },
  { key: "runtime", label: "Runtime & Tools" },
  { key: "integrations", label: "Integrations" },
  { key: "browserTts", label: "Browser TTS" },
  { key: "mcp", label: "MCP Servers" },
];
const activeSection = ref<SectionKey>("general");
const sectionDescriptions: Record<SectionKey, string> = {
  general: "Client-local app settings and runtime identifiers.",
  llm: "Primary provider credentials. Propagates to chat, summary, and specialists by default.",
  memory:
    "Toggle coordinated agent memory. Embeddings only apply when memory is on.",
  archaeology: "Decision lineage, provenance capture, and retrieval controls.",
  summarization: "Control conversation summarization cadence and retention.",
  lexminify:
    "Deterministic provider-path context densification. Default fully off.",
  prompts:
    "Override built-in prompt blocks while keeping custom orchestrator and specialist instructions additive.",
  embeddings: "Single embedding endpoint used when memory is enabled.",
  timeouts: "Global execution time limits and shell safety.",
  observability: "Telemetry export and logging verbosity.",
  web: "Search service integration exposed to tools/UI.",
  databases: "Primary, search, vector, and graph database connection settings.",
  runtime: "Harness, tokenization, evaluation, and agent-runtime controls.",
  integrations: "Authentication, messaging, speech, and MCP configuration.",
  browserTts: "Client-side Supertonic WebGPU voice for chat replies.",
  mcp: "Manage Model Context Protocol servers and connections.",
};

const memoryConfigGroups: ConfigGroup[] = [
  {
    key: "memory",
    title: "Unified memory",
    description:
      "Master switch, retrieval budget, dedicated clients, and unified subsystem settings.",
  },
  {
    key: "evolvingMemory",
    title: "Evolving memory",
    description:
      "Search-synthesis-evolve behavior, RAG, pruning, and lifecycle tuning.",
  },
  {
    key: "beliefMemory",
    title: "Belief memory",
    description:
      "Distillation, retrieval, evidence, promotion, and enforcement controls.",
  },
  {
    key: "magma",
    title: "MAGMA memory",
    description:
      "Multi-graph consolidation, graph lanes, retrieval, and lifecycle behavior.",
  },
  {
    key: "transit",
    title: "Transit memory",
    description:
      "Shared durable-memory search, listing, batch, and vector-search limits.",
  },
];

const providerConfigGroups: ConfigGroup[] = [
  {
    key: "models",
    title: "Model context windows",
    description:
      "Context window (in tokens) per model, plus a catch-all default. Models missing here fall back to a conservative 32k, which truncates tool results and can strand agents in retry loops.",
  },
  {
    key: "llmClient",
    title: "Provider capabilities",
    description:
      "All OpenAI-compatible, Anthropic, Google, caching, headers, and extra-parameter settings.",
  },
  {
    key: "summary",
    title: "Summary provider",
    description:
      "The dedicated summary LLM client and full rolling-summary configuration.",
  },
];

const modelServiceConfigGroups: ConfigGroup[] = [
  {
    key: "embedding",
    title: "Embedding service",
    description:
      "Endpoint timeout, headers, instructions, and vector-generation settings.",
  },
  {
    key: "reranking",
    title: "Reranking service",
    description:
      "Endpoint timeout, headers, model, and query-instruction settings.",
  },
];

const executionConfigGroups: ConfigGroup[] = [
  {
    key: "exec",
    title: "Execution policy",
    description:
      "Command rules, sandbox read paths, terminal capacity, and network policy.",
  },
];

const observabilityConfigGroups: ConfigGroup[] = [
  {
    key: "obs",
    title: "Observability backends",
    description:
      "Local telemetry limits, OTLP export, and ClickHouse reporting configuration.",
  },
];

const databaseConfigGroups: ConfigGroup[] = [
  {
    key: "databases",
    title: "Storage backends",
    description:
      "SQLite, search, vector, graph, chat, connection, and index configuration.",
  },
];

const archaeologyConfigGroups: ConfigGroup[] = [
  {
    key: "archaeology",
    title: "Context archaeology",
    description:
      "Decision archival, distillation, grounding, retrieval, and auto-activation controls.",
  },
];

const runtimeConfigGroups: ConfigGroup[] = [
  {
    key: "__root",
    title: "Core agent runtime",
    description:
      "Workspace, reasoning limits, tool exposure, discovery, and run-time limits.",
    rootKeys: [
      "workdir",
      "systemPrompt",
      "maxSteps",
      "maxToolParallelism",
      "enableTools",
      "requestInfoEnabled",
      "allowTools",
      "maxDiscoveredTools",
      "agentRunTimeoutSeconds",
      "streamRunTimeoutSeconds",
      "workflowTimeoutSeconds",
      "outputTruncateBytes",
    ],
  },
  {
    key: "projects",
    title: "Projects service",
    description:
      "Per-user project workspace roots, limits, and mount behavior.",
  },
  {
    key: "lexMinify",
    title: "Lexical minification",
    description:
      "Provider-bound algorithmic context densification (disabled by default).",
  },
  {
    key: "harness",
    title: "Forge harness",
    description:
      "Guarded-loop mode, recovery, terminal prerequisites, and compaction behavior.",
  },
  {
    key: "codeQA",
    title: "Code quality",
    description:
      "Evaluation limits, policy gates, models, and auto-apply behavior.",
  },
  {
    key: "tokenization",
    title: "Tokenization",
    description: "Accurate-counting cache and heuristic-fallback controls.",
  },
  {
    key: "imageTool",
    title: "Image tool",
    description: "Image-description endpoint and model overrides.",
  },
];

const integrationConfigGroups: ConfigGroup[] = [
  {
    key: "auth",
    title: "Authentication",
    description: "OIDC, OAuth2, session, cookie, and domain-access settings.",
  },
  {
    key: "matrix",
    title: "Matrix gateway",
    description:
      "Homeserver, room routing, sync, and message-processing controls.",
  },
  {
    key: "tts",
    title: "Text to speech",
    description: "Speech endpoint, model, and voice defaults.",
  },
  {
    key: "stt",
    title: "Speech to text",
    description: "Transcription endpoint and model defaults.",
  },
  {
    key: "mcp",
    title: "MCP configuration",
    description:
      "Configured MCP client-server definitions and transport settings.",
  },
];
const currentSectionLabel = computed(
  () => sections.find((s) => s.key === activeSection.value)?.label || "",
);

onMounted(() => {
  try {
    const stored = localStorage.getItem(STORAGE_KEY);
    if (stored) {
      const parsed = JSON.parse(stored) as Settings;
      apiUrl.value = parsed.apiUrl;
    }
  } catch (error) {
    console.warn("Unable to parse stored settings", error);
  }
  loadAgentdSettings();
  void loadProviderAccounts();
  void loadDesktopNotificationState();
  window.addEventListener("message", handleMessage);
  const runtime = (window as Window & { runtime?: DesktopMCPOAuthRuntime })
    .runtime;
  disconnectDesktopMCPOAuth = connectDesktopMCPOAuth({
    host: appHost,
    runtime,
    complete: handleDesktopMCPOAuthCompleted,
  });
});

function accountLabel(provider: string) {
  return provider === "openai-account" ? "ChatGPT" : "Claude";
}

async function loadProviderAccounts() {
  try {
    const accounts = await fetchProviderOAuthAccounts();
    const byProvider = new Map(
      accounts.map((account) => [account.provider, account]),
    );
    providerAccounts.value = ["openai-account", "anthropic-account"].map(
      (provider) => byProvider.get(provider) || { provider, signed_in: false },
    );
  } catch {
    providerAccounts.value = [];
  }
}

function openProviderAccountURL(url: string) {
  const binding = (
    window as Window & {
      go?: {
        desktop?: { Browser?: { OpenExternalURL(url: string): unknown } };
      };
    }
  ).go?.desktop?.Browser;
  if (binding) {
    binding.OpenExternalURL(url);
    return;
  }
  window.open(url, "_blank", "noopener");
}

async function connectProviderAccount(provider: string) {
  try {
    const flow = await startProviderOAuth(provider);
    openProviderAccountURL(flow.auth_url);
    providerAccountStatus.value =
      "Complete sign-in in your browser, then refresh this list.";
  } catch (error: any) {
    providerAccountStatus.value =
      error?.response?.data?.error ||
      error?.message ||
      "Unable to start sign-in.";
  }
}

async function disconnectProviderAccount(provider: string) {
  try {
    await signOutProviderOAuth(provider);
    providerAccountStatus.value = "Signed out.";
    await loadProviderAccounts();
  } catch (error: any) {
    providerAccountStatus.value =
      error?.response?.data?.error || error?.message || "Unable to sign out.";
  }
}

onUnmounted(() => {
  window.removeEventListener("message", handleMessage);
  disconnectDesktopMCPOAuth?.();
});

function persist() {
  const payload: Settings = {
    apiUrl: apiUrl.value,
  };
  localStorage.setItem(STORAGE_KEY, JSON.stringify(payload));
}

function resetToDefaults() {
  localStorage.removeItem(STORAGE_KEY);
  disableDesktopNotifications();
  if (appHost === "desktop") desktopNotificationsState.value = "off";
  apiUrl.value = "";
}

// Appearance panel removed

// User management removed per redesign (admin UI not part of Settings now)
</script>
