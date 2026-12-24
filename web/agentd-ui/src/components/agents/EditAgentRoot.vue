<template>
  <div class="flex h-full min-h-0 flex-col overflow-hidden">
    <!-- Sticky header: title, tabs, and actions -->
    <div class="sticky top-0 z-10 border-b border-border/50 bg-surface">
      <div class="mx-auto w-full max-w-5xl px-4 pb-2 pt-4">
        <div class="min-w-0">
          <h2 class="text-base font-semibold text-foreground">
            {{ headerTitle }}
          </h2>
          <p
            v-if="headerSubtitle"
            class="mt-0.5 text-xs text-subtle-foreground"
          >
            {{ headerSubtitle }}
          </p>
        </div>
      </div>

      <div
        class="mx-auto flex w-full max-w-5xl flex-col gap-3 px-4 pb-3 sm:flex-row sm:items-center sm:justify-between"
      >
        <div
          role="tablist"
          @keydown="navigateTabs"
          aria-label="Edit Agent"
          class="flex min-w-0 flex-wrap gap-2"
        >
          <button
            v-for="t in tabs"
            :key="t.id"
            role="tab"
            :id="`tab-${t.id}`"
            :aria-controls="`panel-${t.id}`"
            :aria-selected="activeTab === t.id ? 'true' : 'false'"
            :tabindex="activeTab === t.id ? 0 : -1"
            type="button"
            class="rounded-full border px-3 py-1.5 text-xs font-semibold transition"
            :class="
              activeTab === t.id
                ? 'border-border/80 bg-surface-muted/60 text-foreground'
                : 'border-border/50 text-subtle-foreground hover:border-border'
            "
            @click="activeTab = t.id"
          >
            <span>{{ t.label }}</span>
            <span
              v-if="tabHasErrors(t.id)"
              class="ml-2 inline-flex h-1.5 w-1.5 rounded-full bg-danger"
            ></span>
          </button>
        </div>

        <div
          class="flex min-w-0 items-center justify-between gap-3 sm:justify-end"
        >
          <div class="min-w-0">
            <span
              :key="saveStatusKey"
              class="inline-flex max-w-full items-center gap-2 truncate rounded-full border px-2.5 py-1 text-xs transition"
              :class="saveStatusClass"
            >
              <span
                class="h-1.5 w-1.5 shrink-0 rounded-full"
                :class="saveStatusDotClass"
              ></span>
              <span class="truncate">{{ saveStatusLabel }}</span>
            </span>
          </div>
          <div class="flex shrink-0 items-center gap-2">
            <button type="button" class="rounded-md border border-border px-3 py-1.5 text-sm" :aria-expanded="testing" @click="testing=!testing">{{testing?'Close test':'Test agent'}}</button>
            <button
              type="button"
              class="rounded-md border border-border/60 px-3 py-1.5 text-sm text-subtle-foreground hover:border-border"
              @click="onCancel"
            >
              Cancel
            </button>
            <button
              type="button"
              class="rounded-md border border-border/60 bg-surface-muted px-3 py-1.5 text-sm font-semibold text-foreground hover:border-border disabled:cursor-not-allowed disabled:opacity-50"
              :disabled="saving"
              @click="onSave"
            >
              {{ saving ? "Saving..." : "Save" }}
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- Scrollable body (single scroll region) -->
    <div
      class="flex min-h-0 flex-1 flex-col overflow-y-auto overflow-x-hidden px-4 pb-6 pt-4 scrollbar-inset"
    >
      <div class="mx-auto flex min-h-0 w-full max-w-5xl flex-1 flex-col">
        <div
          v-if="actionError"
          class="mb-4 rounded-lg border border-danger/60 bg-danger/10 p-3 text-sm text-danger"
        >
          {{ actionError }}
        </div>
        <div
          v-if="successMsg"
          class="mb-4 rounded-lg border border-border/60 bg-surface-muted/30 p-3 text-sm text-foreground"
        >
          {{ successMsg }}
        </div>

        <AgentTrial v-if="testing" :key="initial.id || initial.name" :build="buildPayloadFromDraft" />
        <!-- BASICS -->
        <div
          v-show="activeTab === 'basics'"
          role="tabpanel"
          :id="'panel-basics'"
          :aria-labelledby="'tab-basics'"
          tabindex="0"
          class="flex flex-col gap-4"
        >
          <div
            v-if="submitAttempted && errorsByTab.basics.length"
            class="rounded-lg border border-danger/60 bg-danger/10 p-3 text-sm text-danger"
          >
            <p class="font-semibold">Fix the following to continue:</p>
            <ul class="mt-2 list-disc pl-5">
              <li v-for="e in errorsByTab.basics" :key="e">{{ e }}</li>
            </ul>
          </div>

          <section class="rounded-lg border border-border/60 bg-surface p-6">
            <PanelGroup
              title="Identity"
              helper="Give the agent a stable name and a short description."
            >
              <div class="flex flex-col gap-3">
                <div class="flex flex-col gap-1">
                  <label
                    for="sp-name"
                    class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                    >Name</label
                  >
                  <input
                    id="sp-name"
                    v-model.trim="draft.name"
                    class="w-full rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
                    :disabled="lockName"
                    @blur="touch('name')"
                  />
                  <p
                    v-if="fieldError('name')"
                    class="text-xs text-danger-foreground"
                  >
                    {{ fieldError("name") }}
                  </p>
                </div>

                <div class="flex flex-col gap-1">
                  <label
                    for="sp-description"
                    class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                    >Description</label
                  >
                  <textarea
                    id="sp-description"
                    v-model="draft.description"
                    rows="3"
                    class="w-full resize-y overflow-auto rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
                    @blur="touch('description')"
                  ></textarea>
                </div>
              </div>
            </PanelGroup>

            <PanelGroup
              title="Status"
              helper="Paused agents are not available for use."
            >
              <label
                for="sp-enabled"
                class="flex items-center justify-between gap-4 rounded border border-border/60 bg-surface-muted/20 px-3 py-3"
              >
                <span class="min-w-0">
                  <span class="block text-sm font-medium text-foreground">
                    Enabled
                  </span>
                  <span class="block text-xs text-subtle-foreground">
                    Agent can be selected and used in chats or workflows.
                  </span>
                </span>
                <input
                  id="sp-enabled"
                  type="checkbox"
                  role="switch"
                  class="peer sr-only"
                  :aria-checked="!draft.paused"
                  :checked="!draft.paused"
                  @change="
                    draft.paused = !($event.target as HTMLInputElement).checked
                  "
                />
                <span
                  aria-hidden="true"
                  class="relative h-6 w-11 shrink-0 rounded-full border border-border/70 bg-surface-muted transition-colors after:absolute after:left-0.5 after:top-1/2 after:h-5 after:w-5 after:-translate-y-1/2 after:rounded-full after:bg-foreground after:transition-transform peer-checked:border-accent peer-checked:bg-accent peer-checked:after:translate-x-5 peer-focus-visible:outline peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-ring"
                ></span>
              </label>
            </PanelGroup>

            <PanelGroup
              title="Runtime"
              helper="Select a provider and model. Optionally override the default endpoint."
            >
              <div class="flex flex-col gap-3">
                <Connections @choose="connection => {
                  draft.provider = connection.provider;
                  onProviderChange();
                  draft.useDefaultEndpoint = false;
                  draft.customBaseURL = connection.address;
                  draft.apiKeySecret = connection.key;
                }" />
                <div class="grid gap-3 sm:grid-cols-2">
                  <div class="flex flex-col gap-1">
                    <label
                      for="sp-provider"
                      class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                      >Provider</label
                    >
                    <DropdownSelect
                      id="sp-provider"
                      v-model="draft.provider"
                      :options="providerDropdownOptions"
                      class="w-full text-sm"
                      @update:modelValue="onProviderChange"
                    />
                    <p
                      v-if="fieldError('provider')"
                      class="text-xs text-danger-foreground"
                    >
                      {{ fieldError("provider") }}
                    </p>
                  </div>
                  <div class="flex flex-col gap-1">
                    <label
                      for="sp-model"
                      class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                      >Model</label
                    >
                    <input
                      id="sp-model"
                      v-model.trim="draft.model"
                      class="w-full rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
                      @blur="touch('model')"
                    />
                    <p
                      v-if="fieldError('model')"
                      class="text-xs text-danger-foreground"
                    >
                      {{ fieldError("model") }}
                    </p>
                  </div>
                </div>

                <div
                  class="flex flex-col gap-2 rounded border border-border/60 bg-surface-muted/20 px-3 py-3"
                >
                  <div class="flex items-start justify-between gap-3">
                    <div class="min-w-0">
                      <p class="text-sm font-medium text-foreground">
                        API key secret
                      </p>
                      <p class="text-xs text-subtle-foreground">
                        {{ credentialStatus }}
                      </p>
                    </div>
                    <RouterLink
                      to="/settings"
                      class="shrink-0 rounded border border-border/60 bg-surface px-3 py-1 text-xs font-semibold text-subtle-foreground hover:border-border"
                      @click.prevent="goToSecretsSettings"
                    >
                      Manage secrets…
                    </RouterLink>
                  </div>
                  <DropdownSelect
                    id="sp-api-key-secret"
                    v-model="draft.apiKeySecret"
                    :options="secretDropdownOptions"
                    size="sm"
                    class="w-full"
                    aria-label="Named secret for API key"
                    :disabled="namedSecretsLoading"
                  />
                  <p
                    v-if="namedSecretsError"
                    class="text-xs text-danger-foreground"
                  >
                    {{ namedSecretsError }}
                  </p>
                  <p v-else class="text-xs text-subtle-foreground">
                    Choose a named secret from Settings → Secrets. Values stay
                    encrypted at rest and are never shown here.
                  </p>
                </div>

                <div
                  class="rounded border border-border/60 bg-surface-muted/20 p-3"
                >
                  <label
                    class="inline-flex items-center gap-2 text-sm text-foreground"
                  >
                    <input
                      v-model="draft.useDefaultEndpoint"
                      type="checkbox"
                      class="h-4 w-4"
                    />
                    <span>Use default endpoint (recommended)</span>
                  </label>
                  <p class="mt-1 text-xs text-subtle-foreground">
                    Stores only overrides when you provide a custom endpoint.
                  </p>

                  <div
                    v-if="!draft.useDefaultEndpoint"
                    class="mt-3 flex flex-col gap-1"
                  >
                    <label
                      for="sp-baseurl"
                      class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                      >Custom endpoint</label
                    >
                    <input
                      id="sp-baseurl"
                      v-model.trim="draft.customBaseURL"
                      class="w-full rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
                      placeholder="https://…"
                      @blur="touch('baseURL')"
                    />
                    <p
                      v-if="fieldError('baseURL')"
                      class="text-xs text-danger-foreground"
                    >
                      {{ fieldError("baseURL") }}
                    </p>
                  </div>
                  <div v-else class="mt-3 text-xs text-subtle-foreground">
                    Default:
                    <span class="font-mono">{{ defaultBaseURL || "—" }}</span>
                  </div>
                </div>

                <label
                  class="flex items-start justify-between gap-3 rounded border border-border/60 bg-surface-muted/20 px-3 py-2"
                >
                  <span class="min-w-0">
                    <span class="block text-sm font-medium text-foreground">
                      Image generation
                    </span>
                    <span class="block text-xs text-subtle-foreground">
                      Use the image generation endpoint for every request.
                    </span>
                  </span>
                  <input
                    v-model="draft.imageGeneration"
                    type="checkbox"
                    class="mt-1 h-4 w-4 shrink-0"
                  />
                </label>

                <label
                  class="flex items-start justify-between gap-3 rounded border border-border/60 bg-surface-muted/20 px-3 py-2"
                >
                  <span class="min-w-0">
                    <span class="block text-sm font-medium text-foreground">
                      Video generation
                    </span>
                    <span class="block text-xs text-subtle-foreground">
                      Use the video generation endpoint for every request.
                    </span>
                  </span>
                  <input
                    v-model="draft.videoGeneration"
                    type="checkbox"
                    class="mt-1 h-4 w-4 shrink-0"
                  />
                </label>
              </div>
            </PanelGroup>

            <PanelGroup
              title="Teams"
              helper="Assign this agent to one or more teams."
            >
              <div class="flex flex-col gap-3">
                <input
                  v-model="teamSearch"
                  type="text"
                  placeholder="Search teams"
                  class="w-full rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm text-foreground"
                />
                <div
                  class="max-h-48 overflow-auto rounded-lg border border-border/60 bg-surface"
                >
                  <div
                    v-if="!availableTeams.length"
                    class="px-3 py-3 text-sm text-subtle-foreground"
                  >
                    No teams created yet.
                  </div>
                  <div
                    v-else-if="!filteredTeamOptions.length"
                    class="px-3 py-3 text-sm text-subtle-foreground"
                  >
                    No teams match your search.
                  </div>
                  <label
                    v-for="t in filteredTeamOptions"
                    :key="t"
                    class="flex cursor-pointer items-start gap-3 border-t border-border/40 px-3 py-2 transition-colors first:border-t-0 hover:bg-surface-muted/40"
                  >
                    <input
                      class="mt-1 h-4 w-4 shrink-0"
                      type="checkbox"
                      :checked="selectedTeamsSet.has(t)"
                      @change="
                        setTeamSelected(
                          t,
                          ($event.target as HTMLInputElement).checked,
                        )
                      "
                    />
                    <div class="min-w-0">
                      <p
                        class="break-words text-sm font-medium text-foreground"
                      >
                        {{ t }}
                      </p>
                    </div>
                  </label>
                </div>
              </div>
            </PanelGroup>
          </section>
        </div>

        <!-- PROMPT -->
        <div
          v-show="activeTab === 'prompt'"
          role="tabpanel"
          :id="'panel-prompt'"
          :aria-labelledby="'tab-prompt'"
          tabindex="0"
          class="flex min-h-0 flex-1 flex-col gap-4"
        >
          <div
            v-if="submitAttempted && errorsByTab.prompt.length"
            class="rounded-lg border border-danger/60 bg-danger/10 p-3 text-sm text-danger"
          >
            <p class="font-semibold">Fix the following to continue:</p>
            <ul class="mt-2 list-disc pl-5">
              <li v-for="e in errorsByTab.prompt" :key="e">{{ e }}</li>
            </ul>
          </div>

          <section
            class="flex min-h-0 flex-1 flex-col rounded-lg border border-border/60 bg-surface p-6"
          >
            <PanelGroup
              title="Template"
              helper="Optionally apply a saved prompt template and version."
            >
              <div class="flex flex-col gap-3">
                <div class="grid gap-3 sm:grid-cols-2">
                  <div class="flex flex-col gap-1">
                    <label
                      for="prompt-select"
                      class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                      >Template</label
                    >
                    <DropdownSelect
                      id="prompt-select"
                      v-model="promptApply.promptId"
                      :options="promptDropdownOptions"
                      class="w-full text-sm"
                      @update:modelValue="onSelectPrompt"
                    />
                  </div>
                  <div class="flex flex-col gap-1">
                    <label
                      for="prompt-version-select"
                      class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                      >Version</label
                    >
                    <DropdownSelect
                      id="prompt-version-select"
                      v-model="promptApply.versionId"
                      :options="versionDropdownOptions"
                      class="w-full text-sm"
                      :disabled="!promptApply.promptId || versionsLoading"
                      @update:modelValue="onSelectVersion"
                    />
                  </div>
                </div>

                <div class="flex items-center justify-between gap-2">
                  <p
                    v-if="applyVersionError"
                    class="text-xs text-danger-foreground"
                  >
                    {{ applyVersionError }}
                  </p>
                  <div class="flex items-center gap-2">
                    <button
                      type="button"
                      class="rounded border border-border/60 bg-surface-muted px-3 py-1 text-xs font-semibold text-subtle-foreground hover:border-border disabled:cursor-not-allowed disabled:opacity-50"
                      :disabled="!promptApply.versionId || saving"
                      @click="applySelectedVersion"
                    >
                      {{ saving ? "Saving..." : "Apply" }}
                    </button>
                  </div>
                </div>
              </div>
            </PanelGroup>

            <div
              class="flex min-h-0 flex-1 flex-col border-t border-border/50 pb-0 pt-5"
            >
              <div class="flex flex-wrap items-baseline justify-between gap-2">
                <h3 class="text-sm font-semibold text-foreground">
                  System prompt
                </h3>
                <span class="text-xs text-subtle-foreground">
                  Used as the system instruction for this agent.
                </span>
              </div>
              <label for="sp-system" class="sr-only">System prompt</label>
              <div class="mt-3 flex min-h-0 flex-1 flex-col">
                <CodeEditor
                  class="min-h-0 flex-1"
                  id="sp-system"
                  v-model="draft.system"
                  :showToolbar="true"
                  :formatAction="null"
                  @blur="touch('system')"
                >
                  <template #left>
                    <span
                      >Used as the system instruction for this agent.</span
                    >
                  </template>
                </CodeEditor>
              </div>
              <p
                v-if="fieldError('system')"
                class="mt-1 text-xs text-danger-foreground"
              >
                {{ fieldError("system") }}
              </p>
            </div>
          </section>
        </div>

        <!-- TOOLS -->
        <div
          v-show="activeTab === 'tools'"
          role="tabpanel"
          :id="'panel-tools'"
          :aria-labelledby="'tab-tools'"
          tabindex="0"
          class="flex min-w-0 max-w-full flex-col gap-4 overflow-x-hidden"
        >
          <div
            v-if="submitAttempted && errorsByTab.tools.length"
            class="rounded-lg border border-danger/60 bg-danger/10 p-3 text-sm text-danger"
          >
            <p class="font-semibold">Fix the following to continue:</p>
            <ul class="mt-2 list-disc pl-5">
              <li v-for="e in errorsByTab.tools" :key="e">{{ e }}</li>
            </ul>
          </div>

          <section
            class="min-w-0 max-w-full rounded-lg border border-border/60 bg-surface p-6"
          >
            <PanelGroup
              title="Tool access policy"
              helper="Choose whether this agent may call tools."
            >
              <div class="grid min-w-0 grid-cols-1 gap-2 sm:grid-cols-3">
                <label
                  class="min-w-0 flex cursor-pointer items-start gap-3 rounded-lg border px-3 py-3 transition-colors"
                  :class="
                    draft.toolPolicy === 'none'
                      ? 'border-border/80 bg-surface-muted/60'
                      : 'border-border/50 hover:border-border'
                  "
                >
                  <input
                    class="mt-1 h-4 w-4 shrink-0"
                    type="radio"
                    name="tools-policy"
                    value="none"
                    v-model="draft.toolPolicy"
                  />
                  <div class="min-w-0">
                    <p class="font-medium text-foreground">No tools</p>
                    <p class="break-words text-xs text-subtle-foreground">
                      Agent will never call tools.
                    </p>
                  </div>
                </label>

                <label
                  class="min-w-0 flex cursor-pointer items-start gap-3 rounded-lg border px-3 py-3 transition-colors"
                  :class="
                    draft.toolPolicy === 'any'
                      ? 'border-border/80 bg-surface-muted/60'
                      : 'border-border/50 hover:border-border'
                  "
                >
                  <input
                    class="mt-1 h-4 w-4 shrink-0"
                    type="radio"
                    name="tools-policy"
                    value="any"
                    v-model="draft.toolPolicy"
                  />
                  <div class="min-w-0">
                    <p class="font-medium text-foreground">Allow any tool</p>
                    <p class="break-words text-xs text-subtle-foreground">
                      Every available tool can be invoked.
                    </p>
                  </div>
                </label>

                <label
                  class="min-w-0 flex cursor-pointer items-start gap-3 rounded-lg border px-3 py-3 transition-colors"
                  :class="
                    draft.toolPolicy === 'allow-list'
                      ? 'border-border/80 bg-surface-muted/60'
                      : 'border-border/50 hover:border-border'
                  "
                >
                  <input
                    class="mt-1 h-4 w-4 shrink-0"
                    type="radio"
                    name="tools-policy"
                    value="allow-list"
                    v-model="draft.toolPolicy"
                  />
                  <div class="min-w-0">
                    <p class="font-medium text-foreground">Allow list</p>
                    <p class="break-words text-xs text-subtle-foreground">
                      Only selected tools will be enabled.
                    </p>
                  </div>
                </label>
              </div>
            </PanelGroup>

            <PanelGroup
              title="Behavior"
              helper="Control how this agent interacts with users. Tool search is available whenever tools are enabled."
            >
              <div class="flex flex-col gap-3">
                <label
                  v-if="draft.toolPolicy !== 'none'"
                  class="flex items-center justify-between gap-3 rounded border border-border/60 bg-surface-muted/20 px-3 py-2"
                >
                  <span class="min-w-0">
                    <span class="block text-sm font-medium text-foreground">
                      Request info
                    </span>
                    <span class="block text-xs text-subtle-foreground">
                      Disable for workflow agents that should not wait on users.
                    </span>
                  </span>
                  <input
                    id="sp-request-info"
                    v-model="draft.requestInfoEnabled"
                    type="checkbox"
                    class="peer sr-only"
                  />
                  <span
                    aria-hidden="true"
                    class="relative h-6 w-11 shrink-0 rounded-full border border-border/70 bg-surface-muted transition-colors after:absolute after:left-0.5 after:top-1/2 after:h-5 after:w-5 after:-translate-y-1/2 after:rounded-full after:bg-foreground after:transition-transform peer-checked:border-accent peer-checked:bg-accent peer-checked:after:translate-x-5"
                  ></span>
                </label>
                <label
                  class="flex items-center justify-between gap-3 rounded border border-border/60 bg-surface-muted/20 px-3 py-2"
                >
                  <span class="min-w-0">
                    <span class="block text-sm font-medium text-foreground">
                      Desktop control
                    </span>
                    <span class="block text-xs text-subtle-foreground">
                      Allow this agent to see and control other apps during local chats.
                    </span>
                  </span>
                  <input
                    id="sp-desktop-control"
                    v-model="draft.desktopControl"
                    type="checkbox"
                    class="peer sr-only"
                  />
                  <span
                    aria-hidden="true"
                    class="relative h-6 w-11 shrink-0 rounded-full border border-border/70 bg-surface-muted transition-colors after:absolute after:left-0.5 after:top-1/2 after:h-5 after:w-5 after:-translate-y-1/2 after:rounded-full after:bg-foreground after:transition-transform peer-checked:border-accent peer-checked:bg-accent peer-checked:after:translate-x-5"
                  ></span>
                </label>
              </div>
            </PanelGroup>

            <PanelGroup
              v-if="draft.toolPolicy === 'allow-list'"
              title="Allowed tools"
              helper="Search and select which tools this agent may invoke."
            >
              <div class="flex min-w-0 flex-col gap-3">
                <div class="flex min-w-0 items-center justify-between gap-3">
                  <p class="text-sm text-muted-foreground">
                    Selected:
                    <span class="font-semibold text-foreground">{{
                      allowTools.length
                    }}</span>
                  </p>
                </div>

                <div
                  class="sticky top-0 z-10 -mx-1 border-b border-border/60 bg-surface px-1 pb-3 pt-1 shadow-sm"
                >
                  <label
                    for="sp-tools-search"
                    class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                    >Search tools</label
                  >
                  <input
                    id="sp-tools-search"
                    v-model="toolsSearch"
                    type="text"
                    placeholder="Type to filter by name or description"
                    class="mt-1 w-full rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm text-foreground"
                  />
                </div>

                <p v-if="toolsLoading" class="text-xs text-subtle-foreground">
                  Loading tools…
                </p>
                <p
                  v-else-if="toolsError"
                  class="text-xs text-danger-foreground"
                >
                  {{ toolsError }}
                </p>

                <div
                  v-else
                  class="min-w-0 max-w-full overflow-hidden rounded-lg border border-border/60 bg-surface"
                >
                  <div
                    v-if="!filteredTools.length"
                    class="px-3 py-3 text-sm text-subtle-foreground"
                  >
                    No tools match your search.
                  </div>
                  <label
                    v-for="t in filteredTools"
                    :key="t.name"
                    class="flex min-w-0 cursor-pointer items-start gap-3 border-t border-border/40 px-3 py-2 transition-colors first:border-t-0 hover:bg-surface-muted/40"
                  >
                    <input
                      class="mt-1 h-4 w-4 shrink-0"
                      type="checkbox"
                      :checked="allowToolsSet.has(t.name)"
                      @change="
                        setToolAllowed(
                          t.name,
                          ($event.target as HTMLInputElement).checked,
                        )
                      "
                    />
                    <div class="min-w-0 flex-1">
                      <p class="break-all text-sm font-medium text-foreground">
                        {{ t.name }}
                      </p>
                      <p
                        v-if="t.description"
                        class="mt-0.5 break-words text-xs text-subtle-foreground"
                      >
                        {{ t.description }}
                      </p>
                    </div>
                  </label>
                </div>
              </div>
            </PanelGroup>
          </section>
        </div>

        <!-- ADVANCED -->
        <div
          v-show="activeTab === 'advanced'"
          role="tabpanel"
          :id="'panel-advanced'"
          :aria-labelledby="'tab-advanced'"
          tabindex="0"
          class="flex flex-col gap-4"
        >
          <div
            v-if="submitAttempted && errorsByTab.advanced.length"
            class="rounded-lg border border-danger/60 bg-danger/10 p-3 text-sm text-danger"
          >
            <p class="font-semibold">Fix the following to continue:</p>
            <ul class="mt-2 list-disc pl-5">
              <li v-for="e in errorsByTab.advanced" :key="e">{{ e }}</li>
            </ul>
          </div>

          <section class="rounded-lg border border-border/60 bg-surface p-6">
            <PanelGroup
              title="Summarization"
              helper="Override the summary context window for this agent. Leave blank to use the global summaryContextWindowTokens fallback."
            >
              <div class="flex flex-col gap-1">
                <label
                  for="sp-summary-context"
                  class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
                  >Summary context window (tokens)</label
                >
                <input
                  id="sp-summary-context"
                  v-model="draft.summaryContextWindowTokens"
                  type="number"
                  min="1"
                  step="1"
                  class="w-full rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
                  placeholder="Use global default"
                  @blur="touch('summaryContextWindowTokens')"
                />
                <p
                  v-if="fieldError('summaryContextWindowTokens')"
                  class="text-xs text-danger-foreground"
                >
                  {{ fieldError("summaryContextWindowTokens") }}
                </p>
              </div>
            </PanelGroup>

            <PanelGroup
              title="Extra headers"
              helper="Sent with requests made by this agent."
            >
              <KeyValueTableEditor
                v-model="extraHeadersRows"
                helper="Keys must be unique. Values are strings."
                @editJson="openJsonModal('headers')"
                @blur="touch('extraHeaders')"
              />
            </PanelGroup>

            <PanelGroup
              title="Extra params"
              helper="Additional provider parameters."
            >
              <KeyValueTableEditor
                v-model="extraParamsRows"
                helper='Values are strings by default. JSON values (for example {"type":"adaptive"}, true, 0.2) are preserved as typed values.'
                @editJson="openJsonModal('params')"
                @blur="touch('extraParams')"
              />
            </PanelGroup>

            <HarnessSettings
              :field-error="fieldError"
              :harness-prerequisites-preview="harnessPrerequisitesPreview"
              @touch="touch"
              @edit-prerequisites="openJsonModal('harnessPrerequisites')"
              v-model:enabled="draft.harnessEnabled"
              v-model:mode="draft.harnessMode"
              v-model:max-retries-per-step="draft.harnessMaxRetriesPerStep"
              v-model:max-tool-errors="draft.harnessMaxToolErrors"
              v-model:rescue-enabled="draft.harnessRescueEnabled"
              v-model:terminal-tools="draft.harnessTerminalTools"
              v-model:required-steps="draft.harnessRequiredSteps"
              v-model:compact-enabled="draft.harnessCompactEnabled"
              v-model:compact-keep-recent-steps="
                draft.harnessCompactKeepRecentSteps
              "
              v-model:compact-phase-thresholds="
                draft.harnessCompactPhaseThresholds
              "
            />
          </section>
        </div>
      </div>
    </div>

    <!-- JSON editor modal -->
    <JsonEditorModal
      v-if="showJsonModal"
      :open="showJsonModal"
      :title="jsonModalTitle"
      :subtitle="jsonModalSubtitle"
      :initialText="jsonModalText"
      @cancel="closeJsonModal"
      @apply="applyJson"
    />
  </div>
</template>

<script setup lang="ts">
import Connections from "@/components/settings/Connections.vue";
import { navigateTabs } from "@/lib/tabNavigation";
import AgentTrial from "./AgentTrial.vue";
import { computed, nextTick, onMounted, reactive, ref, watch } from "vue";
import { useQueryClient } from "@tanstack/vue-query";
import { RouterLink, useRouter } from "vue-router";
import DropdownSelect from "@/components/DropdownSelect.vue";
import HarnessSettings from "@/components/agents/edit/HarnessSettings.vue";
import PanelGroup from "@/components/agents/edit/PanelGroup.vue";
import CodeEditor from "@/components/agents/edit/CodeEditor.vue";
import KeyValueTableEditor, {
  type KeyValueRow,
} from "@/components/agents/edit/KeyValueTableEditor.vue";
import JsonEditorModal from "@/components/agents/edit/JsonEditorModal.vue";
import {
  upsertAgent,
  type Agent,
  type AgentHarness,
  type AgentHarnessPrerequisite,
  type AgentProviderDefaults,
} from "@/api/client";
import {
  listPrompts,
  listPromptVersions,
  type Prompt,
  type PromptVersion,
} from "@/api/playground";
import { listNamedSecrets, type NamedSecret } from "@/api/secrets";
import { fetchToolCatalog } from "@/api/tools";
import type { ToolCatalogEntry } from "@/api/tools";
import { mergeAgent } from "@/utils/agents";
import { confirmDialog } from "@/composables/dialogs";

type TabId = "basics" | "prompt" | "tools" | "advanced";
type ToolPolicy = "none" | "any" | "allow-list";
type HarnessMode = "legacy" | "guarded_chat" | "workflow";
type JsonTarget = "headers" | "params" | "harnessPrerequisites";

const defaultHarnessTerminalTools = "agent_response";
const defaultHarnessPhaseThresholds = "0.60, 0.75, 0.90";

const props = withDefaults(
  defineProps<{
    initial: Agent;
    lockName?: boolean;
    providerDefaults?: Record<string, AgentProviderDefaults>;
    providerOptions: string[];
    availableTeams?: string[];
    credentialConfigured?: boolean;
  }>(),
  { lockName: false, credentialConfigured: false },
);

const emit = defineEmits<{ saved: [Agent]; cancel: [] }>();

const qc = useQueryClient();
const router = useRouter();

const activeTab = ref<TabId>("basics");
const tabs = [
  { id: "basics" as const, label: "Basics" },
  { id: "prompt" as const, label: "Prompt" },
  { id: "tools" as const, label: "Tools" },
  { id: "advanced" as const, label: "Advanced" },
];

const touched = ref(new Set<string>());
const submitAttempted = ref(false);
const saving = ref(false);

const actionError = ref<string | null>(null);
const successMsg = ref<string | null>(null);
const saveStatusKey = ref(0);
const preserveNextInitialFeedback = ref(false);

const draft = reactive({
  name: "",
  description: "",
  provider: "",
  model: "",
  apiKeySecret: "",
  summaryContextWindowTokens: "",
  desktopControl: false,
  imageGeneration: false,
  videoGeneration: false,
  paused: false,
  useDefaultEndpoint: true,
  customBaseURL: "",
  system: "",
  toolPolicy: "none" as ToolPolicy,
  requestInfoEnabled: true,
  harnessEnabled: false,
  harnessMode: "guarded_chat" as HarnessMode,
  harnessRescueEnabled: true,
  harnessMaxRetriesPerStep: "3",
  harnessMaxToolErrors: "2",
  harnessTerminalTools: defaultHarnessTerminalTools,
  harnessRequiredSteps: "",
  harnessCompactEnabled: true,
  harnessCompactKeepRecentSteps: "4",
  harnessCompactPhaseThresholds: defaultHarnessPhaseThresholds,
});

const nameLockedAfterSave = ref(false);
const lockName = computed(() => !!props.lockName || nameLockedAfterSave.value);

const baseline = ref<Agent | null>(null);

const extraHeadersRows = ref<KeyValueRow[]>([]);
const extraParamsRows = ref<KeyValueRow[]>([]);
const extraHeadersObj = ref<Record<string, string>>({});
const extraParamsObj = ref<Record<string, any>>({});

const promptHelpOpen = ref(false);
const tools = ref<ToolCatalogEntry[]>([]);
const toolsLoading = ref(false);
const toolsError = ref("");
const toolsSearch = ref("");

const teamSearch = ref("");
const selectedTeams = ref<string[]>([]);

const namedSecrets = ref<NamedSecret[]>([]);
const namedSecretsLoading = ref(false);
const namedSecretsError = ref("");

const showJsonModal = ref(false);
const jsonTarget = ref<JsonTarget>("headers");

// Prompts
const availablePrompts = ref<Prompt[]>([]);
const availableVersions = ref<PromptVersion[]>([]);
const promptsLoading = ref(false);
const versionsLoading = ref(false);
const applyVersionError = ref<string | null>(null);
const promptApply = ref<{ promptId: string; versionId: string }>({
  promptId: "",
  versionId: "",
});

const promptSelectionStoragePrefix = "manifold.agents.promptSelection";

const providerDropdownOptions = computed(() =>
  props.providerOptions.map((opt) => ({ id: opt, label: opt, value: opt })),
);

const availableTeams = computed(() => props.availableTeams || []);
const selectedTeamsSet = computed(() => new Set(selectedTeams.value));
const filteredTeamOptions = computed(() => {
  const q = teamSearch.value.trim().toLowerCase();
  if (!q) return availableTeams.value;
  return availableTeams.value.filter((t) => t.toLowerCase().includes(q));
});

const providerDefaultsForSelected = computed(() => {
  const prov = (draft.provider || "").trim();
  return (
    (props.providerDefaults && prov && props.providerDefaults[prov]) ||
    undefined
  );
});

const defaultBaseURL = computed(
  () => providerDefaultsForSelected.value?.baseURL || "",
);

const headerTitle = computed(() =>
  baseline.value?.name ? "Edit Agent" : "Create Agent",
);
const headerSubtitle = computed(() =>
  baseline.value?.name ? baseline.value.name : null,
);

const allowTools = ref<string[]>([]);
const allowToolsSet = computed(() => new Set(allowTools.value));
const harnessPrerequisitesObj = ref<
  Record<string, AgentHarnessPrerequisite[]>
>({});
const harnessPrerequisitesPreview = computed(() =>
  JSON.stringify(harnessPrerequisitesObj.value || {}, null, 2),
);

const filteredTools = computed(() => {
  const q = toolsSearch.value.trim().toLowerCase();
  if (!q) return tools.value;
  return tools.value.filter((t) => {
    const name = (t.name || "").toLowerCase();
    const desc = (t.description || "").toLowerCase();
    return name.includes(q) || desc.includes(q);
  });
});

const secretDropdownOptions = computed(() => {
  const opts = [
    { id: "", label: "None (use provider default)", value: "" },
    ...namedSecrets.value.map((secret) => ({
      id: secret.name,
      label: secret.description
        ? `${secret.name} — ${secret.description}`
        : secret.name,
      value: secret.name,
    })),
  ];
  const selected = (draft.apiKeySecret || "").trim();
  if (selected && !opts.some((opt) => opt.value === selected)) {
    opts.push({
      id: selected,
      label: `${selected} (missing secret)`,
      value: selected,
    });
  }
  return opts;
});

const credentialStatus = computed(() => {
  const selected = (draft.apiKeySecret || "").trim();
  if (selected) {
    const exists = namedSecrets.value.some((s) => s.name === selected);
    return exists
      ? `Using secret “${selected}”`
      : `Missing secret “${selected}”`;
  }
  if (props.credentialConfigured)
    return "Legacy key configured — select a secret";
  return "Not configured";
});

const saveStatusLabel = computed(() => {
  if (saving.value) return "Saving...";
  if (actionError.value) return "Save failed.";
  if (successMsg.value) return successMsg.value;
  if (isDirty.value) return "Changes not saved.";
  return "Up to date.";
});

const saveStatusClass = computed(() => {
  if (saving.value) {
    return "border-accent/50 bg-accent/10 text-accent animate-pulse";
  }
  if (actionError.value) {
    return "border-danger/50 bg-danger/10 text-danger";
  }
  if (successMsg.value) {
    return "border-success/50 bg-success/10 text-success";
  }
  if (isDirty.value) {
    return "border-warning/50 bg-warning/10 text-warning";
  }
  return "border-border/60 bg-surface-muted/30 text-subtle-foreground";
});

const saveStatusDotClass = computed(() => {
  if (saving.value) return "bg-accent";
  if (actionError.value) return "bg-danger";
  if (successMsg.value) return "bg-success";
  if (isDirty.value) return "bg-warning";
  return "bg-subtle-foreground";
});

function touch(field: string) {
  touched.value.add(field);
}

function tabHasErrors(tab: TabId): boolean {
  return errorsByTab.value[tab].length > 0;
}

function fieldError(field: string): string | null {
  if (!submitAttempted.value && !touched.value.has(field)) return null;
  return fieldErrors.value[field] || null;
}

const fieldErrors = computed<Record<string, string>>(() => {
  const errs: Record<string, string> = {};

  if (!draft.name.trim()) errs.name = "Name is required.";
  if (!draft.provider.trim()) errs.provider = "Provider is required.";
  if (!draft.model.trim()) errs.model = "Model is required.";

  const computedBaseURL = draft.useDefaultEndpoint
    ? defaultBaseURL.value || ""
    : draft.customBaseURL;
  if (!computedBaseURL.trim()) {
    errs.baseURL = draft.useDefaultEndpoint
      ? "Default endpoint is unavailable. Provide a custom endpoint."
      : "Custom endpoint is required when default is disabled.";
  }

  // System prompt can be empty, but keep a basic guard when user touched it.
  if (
    touched.value.has("system") &&
    draft.system != null &&
    typeof draft.system !== "string"
  ) {
    errs.system = "System prompt must be text.";
  }

  const headerRowErrs = validateRows(extraHeadersRows.value);
  if (headerRowErrs.length) errs.extraHeaders = "Fix errors in extra headers.";

  const paramsRowErrs = validateRows(extraParamsRows.value);
  if (paramsRowErrs.length) errs.extraParams = "Fix errors in extra params.";

  const summaryOverride = String(draft.summaryContextWindowTokens || "").trim();
  if (summaryOverride) {
    const parsed = Number(summaryOverride);
    if (!Number.isFinite(parsed) || !Number.isInteger(parsed) || parsed <= 0) {
      errs.summaryContextWindowTokens =
        "Summary context window must be a positive whole number.";
    }
  }

  if (draft.harnessEnabled) {
    if (!isHarnessMode(draft.harnessMode)) {
      errs.harnessMode =
        "Harness mode must be legacy, guarded chat, or workflow.";
    }

    if (parsePositiveWholeNumber(draft.harnessMaxRetriesPerStep) == null) {
      errs.harnessMaxRetriesPerStep =
        "Harness validation retries must be a positive whole number.";
    }

    if (parsePositiveWholeNumber(draft.harnessMaxToolErrors) == null) {
      errs.harnessMaxToolErrors =
        "Harness tool error limit must be a positive whole number.";
    }

    if (splitListText(draft.harnessTerminalTools).length === 0) {
      errs.harnessTerminalTools =
        "Harness terminal tools must include at least one tool.";
    }

    const prereqErrors = validateHarnessPrerequisites(
      harnessPrerequisitesObj.value,
    );
    if (prereqErrors.length) {
      errs.harnessPrerequisites = prereqErrors[0];
    }

    if (draft.harnessCompactEnabled) {
      if (
        parsePositiveWholeNumber(draft.harnessCompactKeepRecentSteps) == null
      ) {
        errs.harnessCompactKeepRecentSteps =
          "Harness compact keep-recent steps must be a positive whole number.";
      }

      if (!parsePhaseThresholds(draft.harnessCompactPhaseThresholds)) {
        errs.harnessCompactPhaseThresholds =
          "Harness compact phase thresholds must be numbers between 0 and 1.";
      }
    }
  }

  return errs;
});

const errorsByTab = computed(() => {
  const basics: string[] = [];
  const prompt: string[] = [];
  const toolsTab: string[] = [];
  const advanced: string[] = [];

  if (fieldErrors.value.name) basics.push(fieldErrors.value.name);
  if (fieldErrors.value.provider) basics.push(fieldErrors.value.provider);
  if (fieldErrors.value.model) basics.push(fieldErrors.value.model);
  if (fieldErrors.value.baseURL) basics.push(fieldErrors.value.baseURL);

  if (fieldErrors.value.system) prompt.push(fieldErrors.value.system);

  const harnessErrorFields = [
    "harnessMode",
    "harnessMaxRetriesPerStep",
    "harnessMaxToolErrors",
    "harnessTerminalTools",
    "harnessPrerequisites",
    "harnessCompactKeepRecentSteps",
    "harnessCompactPhaseThresholds",
  ];
  for (const field of harnessErrorFields) {
    const err = fieldErrors.value[field];
    if (err) advanced.push(err);
  }

  if (fieldErrors.value.extraHeaders)
    advanced.push(fieldErrors.value.extraHeaders);
  if (fieldErrors.value.extraParams)
    advanced.push(fieldErrors.value.extraParams);
  if (fieldErrors.value.summaryContextWindowTokens)
    advanced.push(fieldErrors.value.summaryContextWindowTokens);

  return { basics, prompt, tools: toolsTab, advanced };
});

const testing = ref(false);
const isValid = computed(() => Object.keys(fieldErrors.value).length === 0);

type AgentComparable = Omit<Agent, "id" | "apiKey">;

const baselinePayload = computed<AgentComparable>(() =>
  baseline.value
    ? normalizeComparable(baseline.value)
    : normalizeComparable(buildPayloadFromDraft()),
);

const currentPayload = computed<AgentComparable>(() =>
  normalizeComparable(buildPayloadFromDraft()),
);

const isDirty = computed(
  () =>
    stableStringify(baselinePayload.value) !==
    stableStringify(currentPayload.value),
);

function stableStringify(value: any): string {
  return JSON.stringify(sortKeys(value));
}

function sortKeys(value: any): any {
  if (Array.isArray(value)) return value.map(sortKeys);
  if (!value || typeof value !== "object") return value;
  const keys = Object.keys(value).sort();
  const out: any = {};
  for (const k of keys) out[k] = sortKeys(value[k]);
  return out;
}

function isHarnessMode(value: string): value is HarnessMode {
  return value === "legacy" || value === "guarded_chat" || value === "workflow";
}

function splitListText(value: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of String(value || "").split(/[,\n]+/)) {
    const trimmed = item.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

function normalizeStringList(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of value) {
    const trimmed = String(item || "").trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

function listToText(value: unknown): string {
  return normalizeStringList(value).join("\n");
}

function parsePositiveWholeNumber(value: string): number | null {
  const parsed = Number(String(value || "").trim());
  if (!Number.isFinite(parsed) || !Number.isInteger(parsed) || parsed <= 0) {
    return null;
  }
  return parsed;
}

function normalizedPositiveNumber(value: unknown, fallback: number): number {
  const parsed = Number(value);
  if (!Number.isFinite(parsed) || !Number.isInteger(parsed) || parsed <= 0) {
    return fallback;
  }
  return parsed;
}

function parsePhaseThresholds(value: string): number[] | null {
  const parts = splitListText(value);
  if (!parts.length) return null;
  const out: number[] = [];
  for (const part of parts) {
    const parsed = Number(part);
    if (!Number.isFinite(parsed) || parsed < 0 || parsed > 1) {
      return null;
    }
    out.push(parsed);
  }
  return out;
}

function defaultPhaseThresholds(): number[] {
  return [0.6, 0.75, 0.9];
}

function normalizePhaseThresholds(value: unknown): number[] {
  if (!Array.isArray(value)) return defaultPhaseThresholds();
  const out: number[] = [];
  for (const item of value) {
    const parsed = Number(item);
    if (!Number.isFinite(parsed) || parsed < 0 || parsed > 1) {
      return defaultPhaseThresholds();
    }
    out.push(parsed);
  }
  return out.length ? out : defaultPhaseThresholds();
}

function parseHarnessPrerequisites(raw: unknown): {
  value: Record<string, AgentHarnessPrerequisite[]>;
  errors: string[];
} {
  const errors: string[] = [];
  const out: Record<string, AgentHarnessPrerequisite[]> = {};

  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    return {
      value: out,
      errors: ["Harness tool prerequisites must be a JSON object."],
    };
  }

  for (const [toolName, entries] of Object.entries(raw)) {
    const key = String(toolName || "").trim();
    if (!key) {
      errors.push("Harness prerequisite keys must be tool names.");
      continue;
    }
    if (!Array.isArray(entries)) {
      errors.push(`Harness prerequisites for ${key} must be an array.`);
      continue;
    }

    const next: AgentHarnessPrerequisite[] = [];
    for (const entry of entries) {
      if (!entry || typeof entry !== "object" || Array.isArray(entry)) {
        errors.push(`Harness prerequisite entries for ${key} must be objects.`);
        continue;
      }
      const item = entry as Record<string, unknown>;
      const tool = String(item.tool || "").trim();
      if (!tool) {
        errors.push(`Harness prerequisites for ${key} must include tool.`);
        continue;
      }
      const matchArg = String(item.matchArg || "").trim();
      next.push(matchArg ? { tool, matchArg } : { tool });
    }

    if (next.length) out[key] = next;
  }

  return { value: out, errors };
}

function validateHarnessPrerequisites(
  raw: Record<string, AgentHarnessPrerequisite[]>,
): string[] {
  return parseHarnessPrerequisites(raw).errors;
}

function normalizeHarnessPrerequisites(
  raw: unknown,
): Record<string, AgentHarnessPrerequisite[]> {
  return parseHarnessPrerequisites(raw).value;
}

function defaultHarnessConfig(): AgentHarness {
  return {
    enabled: false,
    mode: "guarded_chat",
    rescueEnabled: true,
    maxRetriesPerStep: 3,
    maxToolErrors: 2,
    terminalTools: ["agent_response"],
    requiredSteps: [],
    toolPrerequisites: {},
    compact: {
      enabled: true,
      keepRecentSteps: 4,
      phaseThresholds: defaultPhaseThresholds(),
    },
  };
}

function normalizeHarness(
  harness: AgentHarness | null | undefined,
): AgentHarness | null {
  if (!harness) return null;
  const compact = harness.compact || defaultHarnessConfig().compact;
  const terminalTools = normalizeStringList(harness.terminalTools);
  return {
    enabled: !!harness.enabled,
    mode: isHarnessMode(harness.mode) ? harness.mode : "guarded_chat",
    rescueEnabled: !!harness.rescueEnabled,
    maxRetriesPerStep: normalizedPositiveNumber(harness.maxRetriesPerStep, 3),
    maxToolErrors: normalizedPositiveNumber(harness.maxToolErrors, 2),
    terminalTools: terminalTools.length ? terminalTools : ["agent_response"],
    requiredSteps: normalizeStringList(harness.requiredSteps),
    toolPrerequisites: normalizeHarnessPrerequisites(
      harness.toolPrerequisites || {},
    ),
    compact: {
      enabled: !!compact.enabled,
      keepRecentSteps: normalizedPositiveNumber(compact.keepRecentSteps, 4),
      phaseThresholds: normalizePhaseThresholds(compact.phaseThresholds),
    },
  };
}

function normalizeComparable(sp: Agent): AgentComparable {
  const allowTools = Array.isArray(sp.allowTools) ? [...sp.allowTools] : [];
  allowTools.sort((a, b) =>
    a.localeCompare(b, undefined, { sensitivity: "base" }),
  );
  const teams = Array.isArray(sp.teams) ? [...sp.teams] : [];
  teams.sort((a, b) => a.localeCompare(b, undefined, { sensitivity: "base" }));

  return {
    name: (sp.name || "").trim(),
    description: sp.description ?? "",
    provider: sp.provider || "",
    baseURL: (sp.baseURL || "").trim(),
    model: (sp.model || "").trim(),
    summaryContextWindowTokens: sp.summaryContextWindowTokens || 0,
    enableTools: !!sp.enableTools,
    requestInfoEnabled: sp.requestInfoEnabled !== false,
    desktopControl: !!sp.desktopControl,
    imageGeneration: !!sp.imageGeneration,
    videoGeneration: !!sp.videoGeneration,
    autoDiscover: !!sp.enableTools,
    paused: !!sp.paused,
    allowTools,
    system: sp.system || "",
    promptId: sp.promptId || "",
    promptVersionId: sp.promptVersionId || "",
    extraHeaders: sp.extraHeaders || {},
    extraParams: sp.extraParams || {},
    teams,
    harness: normalizeHarness(sp.harness),
  };
}

function normalizePayload(sp: Agent): Agent {
  return {
    ...sp,
    name: (sp.name || "").trim(),
    description: sp.description ?? "",
    provider: sp.provider || "",
    baseURL: (sp.baseURL || "").trim(),
    model: (sp.model || "").trim(),
    summaryContextWindowTokens: sp.summaryContextWindowTokens || 0,
    enableTools: !!sp.enableTools,
    requestInfoEnabled: sp.requestInfoEnabled !== false,
    desktopControl: !!sp.desktopControl,
    imageGeneration: !!sp.imageGeneration,
    videoGeneration: !!sp.videoGeneration,
    autoDiscover: !!sp.enableTools,
    paused: !!sp.paused,
    // API responses redact secrets to [REDACTED]; never treat that placeholder as a real key.
    apiKey: sp.apiKey && sp.apiKey !== "[REDACTED]" ? sp.apiKey : undefined,
    apiKeySecret: (sp.apiKeySecret || "").trim() || undefined,
    allowTools: Array.isArray(sp.allowTools) ? sp.allowTools : [],
    system: sp.system || "",
    promptId: sp.promptId || "",
    promptVersionId: sp.promptVersionId || "",
    extraHeaders: sp.extraHeaders || {},
    extraParams: sp.extraParams || {},
    teams: Array.isArray(sp.teams) ? sp.teams : [],
    harness: normalizeHarness(sp.harness),
  };
}

function validateRows(rows: KeyValueRow[]): string[] {
  const errors: string[] = [];
  const seen = new Set<string>();

  for (const r of rows) {
    const key = (r.key || "").trim();
    if (!key) {
      errors.push("Key is required.");
      continue;
    }
    const norm = key.toLowerCase();
    if (seen.has(norm)) {
      errors.push("Duplicate key.");
      continue;
    }
    seen.add(norm);
  }

  return errors;
}

function rowsToHeaders(rows: KeyValueRow[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const r of rows) {
    const key = r.key.trim();
    if (!key) continue;
    out[key] = r.value;
  }
  return out;
}

function rowsToParams(rows: KeyValueRow[]): Record<string, any> {
  const out: Record<string, any> = {};
  for (const r of rows) {
    const key = r.key.trim();
    if (!key) continue;
    out[key] = parseParamValue(r.value);
  }
  return out;
}

function parseParamValue(value: string): any {
  const raw = String(value ?? "");
  const trimmed = raw.trim();
  if (!trimmed) return "";

  try {
    return JSON.parse(trimmed);
  } catch {
    return raw;
  }
}

function objectToRows(obj: Record<string, any>): KeyValueRow[] {
  return Object.entries(obj || {}).map(([k, v]) => ({
    id: crypto.randomUUID(),
    key: String(k),
    value: typeof v === "string" ? v : JSON.stringify(v),
  }));
}

function harnessFromDraft(): AgentHarness {
  return {
    enabled: !!draft.harnessEnabled,
    mode: isHarnessMode(draft.harnessMode) ? draft.harnessMode : "guarded_chat",
    rescueEnabled: !!draft.harnessRescueEnabled,
    maxRetriesPerStep:
      parsePositiveWholeNumber(draft.harnessMaxRetriesPerStep) || 3,
    maxToolErrors: parsePositiveWholeNumber(draft.harnessMaxToolErrors) || 2,
    terminalTools: splitListText(draft.harnessTerminalTools),
    requiredSteps: splitListText(draft.harnessRequiredSteps),
    toolPrerequisites: normalizeHarnessPrerequisites(
      harnessPrerequisitesObj.value,
    ),
    compact: {
      enabled: !!draft.harnessCompactEnabled,
      keepRecentSteps:
        parsePositiveWholeNumber(draft.harnessCompactKeepRecentSteps) || 4,
      phaseThresholds:
        parsePhaseThresholds(draft.harnessCompactPhaseThresholds) ||
        defaultPhaseThresholds(),
    },
  };
}

function harnessMatches(a: AgentHarness, b: AgentHarness): boolean {
  return (
    JSON.stringify(normalizeHarness(a)) === JSON.stringify(normalizeHarness(b))
  );
}

function buildHarnessFromDraft(): AgentHarness | null {
  const harness = harnessFromDraft();
  const existing = normalizeHarness(baseline.value?.harness);
  if (!existing && harnessMatches(harness, defaultHarnessConfig())) {
    return null;
  }
  return harness;
}

function buildPayloadFromDraft(): Agent {
  const defaults = providerDefaultsForSelected.value;
  const baseURL = draft.useDefaultEndpoint
    ? defaults?.baseURL || ""
    : draft.customBaseURL;

  const toolPolicy = draft.toolPolicy;
  const enableTools = toolPolicy !== "none";
  const allow = toolPolicy === "allow-list" ? allowTools.value : [];

  const payload: Agent = {
    // Preserve the existing id (if any) so updates use PUT instead of POST.
    id: baseline.value?.id,
    name: draft.name.trim(),
    description: (draft.description || "").trim() || undefined,
    provider: (draft.provider || "").trim(),
    model: (draft.model || "").trim(),
    baseURL: (baseURL || "").trim(),
    apiKeySecret: (draft.apiKeySecret || "").trim(),
    summaryContextWindowTokens: 0,
    enableTools,
    requestInfoEnabled: !!draft.requestInfoEnabled,
    desktopControl: !!draft.desktopControl,
    imageGeneration: !!draft.imageGeneration,
    videoGeneration: !!draft.videoGeneration,
    autoDiscover: enableTools,
    paused: !!draft.paused,
    allowTools: allow,
    system: draft.system,
    promptId: promptApply.value.promptId,
    promptVersionId: promptApply.value.versionId,
    extraHeaders: extraHeadersObj.value,
    extraParams: extraParamsObj.value,
    teams: selectedTeams.value,
    harness: buildHarnessFromDraft(),
  };

  const summaryOverride = String(draft.summaryContextWindowTokens || "").trim();
  if (summaryOverride) {
    const parsed = Number(summaryOverride);
    if (Number.isFinite(parsed) && Number.isInteger(parsed) && parsed > 0) {
      payload.summaryContextWindowTokens = parsed;
    }
  }

  return payload;
}

function focusFirstInvalid() {
  const order: Array<{ field: string; tab: TabId; el: string }> = [
    { field: "name", tab: "basics", el: "sp-name" },
    { field: "provider", tab: "basics", el: "sp-provider" },
    { field: "model", tab: "basics", el: "sp-model" },
    { field: "baseURL", tab: "basics", el: "sp-baseurl" },
    { field: "harnessMode", tab: "advanced", el: "sp-harness-mode" },
    {
      field: "harnessMaxRetriesPerStep",
      tab: "advanced",
      el: "sp-harness-max-retries",
    },
    {
      field: "harnessMaxToolErrors",
      tab: "advanced",
      el: "sp-harness-max-tool-errors",
    },
    {
      field: "harnessTerminalTools",
      tab: "advanced",
      el: "sp-harness-terminal-tools",
    },
    {
      field: "harnessPrerequisites",
      tab: "advanced",
      el: "sp-harness-prerequisites",
    },
    {
      field: "harnessCompactKeepRecentSteps",
      tab: "advanced",
      el: "sp-harness-compact-keep",
    },
    {
      field: "harnessCompactPhaseThresholds",
      tab: "advanced",
      el: "sp-harness-phase-thresholds",
    },
  ];

  for (const item of order) {
    if (fieldErrors.value[item.field]) {
      activeTab.value = item.tab;
      nextTick(() => {
        const target = document.getElementById(item.el) as HTMLElement | null;
        target?.focus();
      });
      return;
    }
  }
}

function bumpSaveStatus() {
  saveStatusKey.value += 1;
}

async function saveAgent(successMessage = "Saved."): Promise<boolean> {
  submitAttempted.value = true;
  actionError.value = null;
  successMsg.value = null;
  bumpSaveStatus();

  // Keep objects in sync with table editors.
  extraHeadersObj.value = rowsToHeaders(extraHeadersRows.value);
  extraParamsObj.value = rowsToParams(extraParamsRows.value);

  if (!isValid.value) {
    focusFirstInvalid();
    return false;
  }

  try {
    saving.value = true;
    const saved = await upsertAgent(buildPayloadFromDraft());

    // Re-initialize both baseline and draft from the saved data to ensure sync.
    // This also resets error/dirty tracking; set the success message after.
    initFromInitial(saved);
    successMsg.value = successMessage;
    bumpSaveStatus();

    // Update every mounted consumer immediately, then refresh from the
    // backend so the cache converges to the authoritative state.
    qc.setQueryData<Agent[]>(["agents"], (current) =>
      mergeAgent(current, saved),
    );

    await qc.invalidateQueries({ queryKey: ["agents"] });
    await qc.invalidateQueries({ queryKey: ["agent-status"] });

    preserveNextInitialFeedback.value = true;
    emit("saved", saved);
    return true;
  } catch (e: any) {
    const msg = e?.response?.data || e?.message || "Failed to save agent.";
    actionError.value = String(msg);
    bumpSaveStatus();
    return false;
  } finally {
    saving.value = false;
  }
}

async function onSave() {
  await saveAgent();
}

async function onCancel() {
  if (isDirty.value) {
    const ok = await confirmDialog("Discard unsaved changes?", {
      title: "Discard changes",
      confirmLabel: "Discard",
      destructive: true,
    });
    if (!ok) return;
  }
  emit("cancel");
}

function onProviderChange() {
  touch("provider");
  const defaults = providerDefaultsForSelected.value;
  if (defaults) {
    if (!draft.model.trim()) draft.model = defaults.model || "";
    if (draft.useDefaultEndpoint) {
      draft.customBaseURL = "";
    }
    // Replace the Advanced-tab extra params with the selected provider's defaults.
    applyProviderExtraParamDefaults(defaults.extraParams || {});
  }
}

// applyProviderExtraParamDefaults populates the Advanced-tab extra params from a
// provider's default params object (deep-copied so edits don't mutate defaults).
function applyProviderExtraParamDefaults(params: Record<string, any>) {
  const next = { ...(params || {}) };
  extraParamsObj.value = next;
  extraParamsRows.value = objectToRows(next);
}

async function ensurePromptsLoaded() {
  if (availablePrompts.value.length > 0 || promptsLoading.value) return;
  try {
    promptsLoading.value = true;
    availablePrompts.value = await listPrompts();
  } catch (err: any) {
    applyVersionError.value = err?.message || "Failed to load prompts.";
  } finally {
    promptsLoading.value = false;
  }
}

function promptSelectionStorageKey(): string {
  const agentName =
    baseline.value?.name || draft.name || props.initial?.name || "new";
  return `${promptSelectionStoragePrefix}:${agentName}`;
}

function persistPromptSelection() {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(
      promptSelectionStorageKey(),
      JSON.stringify({
        promptId: promptApply.value.promptId,
        versionId: promptApply.value.versionId,
      }),
    );
  } catch {
    // Non-critical UI preference.
  }
}

function readPromptSelection(): { promptId: string; versionId: string } | null {
  if (typeof window === "undefined") return null;
  try {
    const raw = window.localStorage.getItem(promptSelectionStorageKey());
    if (!raw) return null;
    const parsed = JSON.parse(raw) as {
      promptId?: unknown;
      versionId?: unknown;
    };
    return {
      promptId: typeof parsed.promptId === "string" ? parsed.promptId : "",
      versionId: typeof parsed.versionId === "string" ? parsed.versionId : "",
    };
  } catch {
    return null;
  }
}

async function loadPromptVersions(promptId: string) {
  availableVersions.value = [];
  if (!promptId) return;
  versionsLoading.value = true;
  availableVersions.value = await listPromptVersions(promptId);
}

async function restorePromptSelection() {
  let selection =
    props.initial.promptId && props.initial.promptVersionId
      ? {
          promptId: props.initial.promptId,
          versionId: props.initial.promptVersionId,
        }
      : readPromptSelection();
  if (!selection?.promptId && !props.lockName) {
    const manifoldPrompt = availablePrompts.value.find(
      (prompt) => prompt.name.trim().toLowerCase() === "manifold",
    );
    if (manifoldPrompt) {
      await loadPromptVersions(manifoldPrompt.id);
      const manifoldVersion = availableVersions.value.find(
        (version) => version.semver === "1.0",
      );
      selection = {
        promptId: manifoldPrompt.id,
        versionId: manifoldVersion?.id || "",
      };
    }
  }
  if (!selection?.promptId) return;
  if (
    availablePrompts.value.length &&
    !availablePrompts.value.some((p) => p.id === selection.promptId)
  ) {
    return;
  }

  promptApply.value.promptId = selection.promptId;
  promptApply.value.versionId = "";
  applyVersionError.value = null;

  try {
    await loadPromptVersions(selection.promptId);
    if (
      selection.versionId &&
      availableVersions.value.some((v) => v.id === selection.versionId)
    ) {
      promptApply.value.versionId = selection.versionId;
    }
  } catch (err: any) {
    applyVersionError.value = err?.message || "Failed to load versions.";
  } finally {
    versionsLoading.value = false;
  }
}

async function onSelectPrompt() {
  promptApply.value.versionId = "";
  availableVersions.value = [];
  applyVersionError.value = null;
  persistPromptSelection();
  if (!promptApply.value.promptId) return;
  try {
    await loadPromptVersions(promptApply.value.promptId);
  } catch (err: any) {
    applyVersionError.value = err?.message || "Failed to load versions.";
  } finally {
    versionsLoading.value = false;
  }
}

function onSelectVersion() {
  applyVersionError.value = null;
  persistPromptSelection();
}

const promptDropdownOptions = computed(() => [
  {
    id: "",
    label: promptsLoading.value ? "Loading…" : "Select prompt",
    value: "",
  },
  ...availablePrompts.value.map((p) => ({
    id: p.id,
    label: p.name,
    value: p.id,
  })),
]);

const versionDropdownOptions = computed(() => [
  {
    id: "",
    label: versionsLoading.value ? "Loading…" : "Select version",
    value: "",
  },
  ...availableVersions.value.map((v) => ({
    id: v.id,
    label: v.semver || formatDate(v.createdAt),
    value: v.id,
  })),
]);

function formatDate(value?: string) {
  if (!value) return "—";
  try {
    return new Date(value).toLocaleString();
  } catch {
    return value;
  }
}

async function applySelectedVersion() {
  applyVersionError.value = null;
  const vid = promptApply.value.versionId;
  if (!vid) return;
  const v = availableVersions.value.find((x) => x.id === vid);
  if (!v) {
    applyVersionError.value = "Prompt version not found.";
    return;
  }

  if (isDirty.value && draft.system.trim()) {
    const ok = await confirmDialog(
      "Apply this version and overwrite current prompt edits?",
      { title: "Apply prompt version", confirmLabel: "Apply" },
    );
    if (!ok) return;
  }

  draft.system = v.template || "";
  touch("system");
  persistPromptSelection();
  if (!draft.system.trim()) {
    applyVersionError.value = "Selected prompt version has an empty template.";
    return;
  }
  const saved = await saveAgent("Saved prompt template.");
  if (saved) persistPromptSelection();
}

async function loadTools() {
  if (toolsLoading.value) return;
  toolsLoading.value = true;
  toolsError.value = "";
  try {
    const resp = await fetchToolCatalog().catch(() => [] as ToolCatalogEntry[]);
    tools.value = resp
      .filter((t) => !!t?.name)
      .sort((a, b) =>
        a.name.localeCompare(b.name, undefined, { sensitivity: "base" }),
      );
  } catch (err: any) {
    toolsError.value = err?.message ?? "Failed to load tools";
  } finally {
    toolsLoading.value = false;
  }
}

function setToolAllowed(name: string, allowed: boolean) {
  const toolName = (name || "").trim();
  if (!toolName) return;

  const existing = allowToolsSet.value;
  const next = new Set(existing);
  if (allowed) next.add(toolName);
  else next.delete(toolName);
  allowTools.value = Array.from(next).sort((a, b) =>
    a.localeCompare(b, undefined, { sensitivity: "base" }),
  );
}

function setTeamSelected(name: string, selected: boolean) {
  const teamName = (name || "").trim();
  if (!teamName) return;
  const next = new Set(selectedTeams.value);
  if (selected) next.add(teamName);
  else next.delete(teamName);
  selectedTeams.value = Array.from(next).sort((a, b) =>
    a.localeCompare(b, undefined, { sensitivity: "base" }),
  );
}

function goToSecretsSettings() {
  void router.push({ path: "/settings", query: { section: "secrets" } });
}

async function loadNamedSecrets() {
  namedSecretsLoading.value = true;
  namedSecretsError.value = "";
  try {
    namedSecrets.value = await listNamedSecrets();
  } catch (e: any) {
    namedSecretsError.value =
      e?.response?.data || e?.message || "Failed to load secrets.";
    namedSecrets.value = [];
  } finally {
    namedSecretsLoading.value = false;
  }
}

const jsonModalTitle = computed(() =>
  jsonTarget.value === "headers"
    ? "Edit extra headers as JSON"
    : jsonTarget.value === "params"
      ? "Edit extra params as JSON"
      : "Edit tool prerequisites as JSON",
);
const jsonModalSubtitle = computed(() =>
  jsonTarget.value === "headers"
    ? "Must be a JSON object of string values."
    : jsonTarget.value === "params"
      ? "Must be a JSON object."
      : 'Use {"targetTool":[{"tool":"requiredTool","matchArg":"optionalArg"}]}.',
);

const jsonModalText = computed(() => {
  const obj =
    jsonTarget.value === "headers"
      ? extraHeadersObj.value
      : jsonTarget.value === "params"
        ? extraParamsObj.value
        : harnessPrerequisitesObj.value;
  return JSON.stringify(obj || {}, null, 2);
});

function openJsonModal(target: JsonTarget) {
  jsonTarget.value = target;
  showJsonModal.value = true;
}

function closeJsonModal() {
  showJsonModal.value = false;
}

function applyJson(obj: any) {
  if (!obj || typeof obj !== "object" || Array.isArray(obj)) {
    actionError.value = "JSON must be an object.";
    return;
  }

  if (jsonTarget.value === "headers") {
    const headers: Record<string, string> = {};
    for (const [k, v] of Object.entries(obj)) {
      headers[String(k)] = typeof v === "string" ? v : JSON.stringify(v);
    }
    extraHeadersObj.value = headers;
    extraHeadersRows.value = objectToRows(headers);
  } else if (jsonTarget.value === "params") {
    extraParamsObj.value = obj;
    extraParamsRows.value = objectToRows(obj);
  } else {
    const parsed = parseHarnessPrerequisites(obj);
    if (parsed.errors.length) {
      actionError.value = parsed.errors[0];
      return;
    }
    harnessPrerequisitesObj.value = parsed.value;
    touch("harnessPrerequisites");
  }

  showJsonModal.value = false;
}

function initHarnessDraft(harness: AgentHarness | null | undefined) {
  const normalized = normalizeHarness(harness);
  const cfg = normalized || defaultHarnessConfig();

  draft.harnessEnabled = !!cfg.enabled;
  draft.harnessMode = isHarnessMode(cfg.mode) ? cfg.mode : "guarded_chat";
  draft.harnessRescueEnabled = !!cfg.rescueEnabled;
  draft.harnessMaxRetriesPerStep = String(cfg.maxRetriesPerStep || 3);
  draft.harnessMaxToolErrors = String(cfg.maxToolErrors || 2);
  draft.harnessTerminalTools =
    listToText(cfg.terminalTools) || defaultHarnessTerminalTools;
  draft.harnessRequiredSteps = listToText(cfg.requiredSteps);
  draft.harnessCompactEnabled = !!cfg.compact.enabled;
  draft.harnessCompactKeepRecentSteps = String(
    cfg.compact.keepRecentSteps || 4,
  );
  draft.harnessCompactPhaseThresholds =
    cfg.compact.phaseThresholds?.length > 0
      ? cfg.compact.phaseThresholds.join(", ")
      : defaultHarnessPhaseThresholds;
  harnessPrerequisitesObj.value = normalizeHarnessPrerequisites(
    cfg.toolPrerequisites || {},
  );
}

function initFromInitial(sp: Agent, clearFeedback = true) {
  const normalized = normalizePayload(sp);
  baseline.value = normalizePayload(sp);
  nameLockedAfterSave.value = !!props.lockName;

  draft.name = normalized.name || "";
  draft.description = normalized.description || "";
  draft.provider = normalized.provider || props.providerOptions[0] || "";
  draft.model = normalized.model || "";
  draft.apiKeySecret = (normalized.apiKeySecret || "").trim();
  draft.desktopControl = !!normalized.desktopControl;
  draft.imageGeneration = !!normalized.imageGeneration;
  draft.videoGeneration = !!normalized.videoGeneration;
  draft.paused = !!normalized.paused;
  draft.system = normalized.system || "";
  promptApply.value = {
    promptId: normalized.promptId || "",
    versionId: normalized.promptVersionId || "",
  };
  draft.summaryContextWindowTokens = normalized.summaryContextWindowTokens
    ? String(normalized.summaryContextWindowTokens)
    : "";

  // endpoint defaults
  const defaults = props.providerDefaults?.[draft.provider];
  const defaultUrl = defaults?.baseURL || "";
  if (
    !normalized.baseURL ||
    (defaultUrl && normalized.baseURL === defaultUrl)
  ) {
    draft.useDefaultEndpoint = true;
    draft.customBaseURL = "";
  } else {
    draft.useDefaultEndpoint = false;
    draft.customBaseURL = normalized.baseURL;
  }

  // tools policy
  if (!normalized.enableTools) {
    draft.toolPolicy = "none";
    allowTools.value = [];
  } else if (normalized.allowTools && normalized.allowTools.length) {
    draft.toolPolicy = "allow-list";
    allowTools.value = [...normalized.allowTools];
  } else {
    draft.toolPolicy = "any";
    allowTools.value = [];
  }

  draft.requestInfoEnabled = normalized.requestInfoEnabled !== false;

  selectedTeams.value = Array.isArray(normalized.teams)
    ? [...normalized.teams]
    : [];

  // advanced
  extraHeadersObj.value = normalized.extraHeaders || {};
  extraHeadersRows.value = objectToRows(extraHeadersObj.value);
  // Seed the provider's default extra params when the agent has none saved
  // (e.g. a newly created agent), so defaults are visible in the Advanced tab.
  const savedParams = normalized.extraParams || {};
  const seedParams =
    Object.keys(savedParams).length > 0
      ? savedParams
      : props.providerDefaults?.[draft.provider]?.extraParams || {};
  applyProviderExtraParamDefaults(seedParams);
  initHarnessDraft(normalized.harness);

  touched.value = new Set();
  submitAttempted.value = false;
  if (clearFeedback) {
    actionError.value = null;
    successMsg.value = null;
  }
}

watch(
  () => props.initial,
  (sp) => {
    if (!sp) return;
    const clearFeedback = !preserveNextInitialFeedback.value;
    preserveNextInitialFeedback.value = false;
    initFromInitial({ ...sp, apiKey: "" }, clearFeedback);
    void (async () => {
      await ensurePromptsLoaded();
      await restorePromptSelection();
    })();
  },
  { immediate: true },
);

watch(
  () => draft.useDefaultEndpoint,
  (useDefault) => {
    if (!useDefault && !draft.customBaseURL.trim()) {
      draft.customBaseURL = defaultBaseURL.value || "";
    }
    if (useDefault) {
      draft.customBaseURL = "";
    }
  },
);

watch(
  () => extraHeadersRows.value,
  (rows) => {
    extraHeadersObj.value = rowsToHeaders(rows);
  },
  { deep: true },
);

watch(
  () => extraParamsRows.value,
  (rows) => {
    // Table editor is string-first.
    extraParamsObj.value = rowsToParams(rows);
  },
  { deep: true },
);

watch(
  () => draft.toolPolicy,
  (policy) => {
    if (policy !== "allow-list") {
      allowTools.value = [];
    }
  },
);

onMounted(() => {
  void (async () => {
    await ensurePromptsLoaded();
    await restorePromptSelection();
  })();
  void loadTools();
  void loadNamedSecrets();
});
</script>
