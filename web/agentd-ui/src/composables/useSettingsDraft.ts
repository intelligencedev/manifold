import { computed, onScopeDispose, ref } from "vue";
import {
  fetchAgentdSettings,
  updateAgentdSettings,
  type AgentdSettings,
} from "@/api/client";
import {
  normalizeAgentdSettings,
  draftChanges,
  promptOverrideFields,
} from "@/config/settingsDraft";
import { useTtsStore } from "@/stores/tts";

function saveFailure(error: unknown) {
  const response =
    error && typeof error === "object" && "response" in error
      ? error.response
      : null;
  const status =
    response && typeof response === "object" && "status" in response
      ? response.status
      : undefined;
  if (status === 409) return "Settings changed. Reload before saving again.";
  if (status === 400 || status === 422)
    return "Check the fields in this section and try again.";
  return "Unable to save settings. Your changes are still here.";
}

export function useSettingsDraft(appHost: "desktop" | "web") {
  const agentdSettings = ref<AgentdSettings>(normalizeAgentdSettings());
  const agentdLoading = ref(false);
  const agentdSaving = ref(false);
  const agentdLoadError = ref("");
  const agentdSaveError = ref("");
  const agentdSuccess = ref("");
  const ttsStore = useTtsStore();
  const saved = ref<AgentdSettings>(normalizeAgentdSettings());
  const hasDraftChanges = computed(() => {
    const diff = draftChanges(
      saved.value,
      normalizeAgentdSettings(agentdSettings.value),
    );
    delete diff.summaryTokenBudget;
    return Object.keys(diff).length > 0;
  });
  let disposed = false;
  onScopeDispose(() => {
    disposed = true;
  });
  const savedSandboxModeSelection = ref("enforced");
  const sandboxModeSelection = computed({
    get: () => agentdSettings.value.sandboxModePending || "enforced",
    set: (value: string) => {
      agentdSettings.value.sandboxModePending = value;
    },
  });

  // A panel response replaces only its own saved values. Preserve both an
  // unrelated draft and any edits made while the request was outstanding.
  function accept(data: Partial<AgentdSettings>, base?: AgentdSettings) {
    const remaining = base ? draftChanges(base, agentdSettings.value) : {};
    delete remaining.summaryTokenBudget;
    saved.value = normalizeAgentdSettings(data);
    savedSandboxModeSelection.value =
      saved.value.sandboxModePending || "enforced";
    agentdSettings.value = {
      ...(JSON.parse(JSON.stringify(saved.value)) as AgentdSettings),
      ...remaining,
    };
  }
  async function loadAgentdSettings() {
    if (agentdLoading.value || agentdSaving.value) return;
    agentdLoading.value = true;
    agentdLoadError.value = agentdSaveError.value = agentdSuccess.value = "";
    try {
      const data = await fetchAgentdSettings();
      if (!disposed) accept(data);
    } catch {
      agentdLoadError.value = "Unable to load settings. Try loading again.";
    } finally {
      agentdLoading.value = false;
    }
  }

  async function persist(
    changes: Partial<AgentdSettings>,
    message: string,
    base: AgentdSettings,
    group?: string,
  ): Promise<boolean> {
    if (disposed || agentdLoading.value || agentdSaving.value) return false;
    agentdSaving.value = true;
    agentdSaveError.value = agentdSuccess.value = "";
    try {
      const result = await updateAgentdSettings(changes);
      if (disposed) return false;
      if (result && typeof result === "object" && Object.keys(result).length) {
        accept(result, base);
      } else {
        try {
          const refreshed = await fetchAgentdSettings();
          if (disposed) return false;
          accept(refreshed, base);
        } catch {
          agentdSaveError.value =
            "Saved, but the latest values could not be loaded. Reload to verify them.";
          return false;
        }
      }
      agentdSuccess.value = message;
      if (group === "tts") await ttsStore.loadServerSettings();
      return true;
    } catch (error) {
      agentdSaveError.value = saveFailure(error);
      return false;
    } finally {
      agentdSaving.value = false;
    }
  }

  function saveConfigGroup(group: string, value: unknown) {
    const patch: Partial<AgentdSettings> = { configPatch: { [group]: value } };
    if (
      appHost === "desktop" &&
      [
        "tts",
        "stt",
        "decisions",
        "models",
        "archaeology",
        "harness",
        "skillState",
        "imageTool",
        "toolDefaults",
      ].includes(group)
    )
      patch.settingsRevision = saved.value.settingsRevision;
    if (group === "providerOptions")
      patch.providerRevision = saved.value.providerRevision;
    const live: Record<string, string> = {
      providerOptions: "Provider options",
      tts: "Text to speech settings",
      decisions: "Decisions defaults",
    };
    if (appHost === "desktop") {
      live.stt = "Transcription settings";
      live.models = "Model context windows";
    }
    const message = live[group]
      ? live[group] + " saved and active."
      : "Settings saved. Restart required.";
    return persist(patch, message, saved.value, group);
  }
  function saveMemorySettings({
    configPatch,
  }: {
    configPatch: Record<string, unknown>;
  }) {
    return persist(
      appHost === "desktop"
        ? {
            settingsRevision: saved.value.settingsRevision,
            configPatch: {
              memory: configPatch.memory,
              transit: configPatch.transit,
            },
          }
        : { configPatch },
      "Memory settings saved. Restart required.",
      saved.value,
    );
  }
  function executionSaved(previous: number, revision: number) {
    for (const data of [saved.value, agentdSettings.value]) {
      if (previous === data.settingsRevision) data.settingsRevision = revision;
      if (previous && previous === data.providerRevision)
        data.providerRevision = revision;
    }
  }
  function primaryDisconnected(previous: number, revision: number) {
    for (const data of [saved.value, agentdSettings.value]) {
      if (data.providerRevision !== previous) continue;
      data.settingsRevision = revision;
      data.disconnectPending = true;
      delete data.providerRevision;
      delete data.providerOptions;
    }
  }
  async function saveAgentdSettings() {
    const payload = normalizeAgentdSettings(agentdSettings.value);
    const edited = draftChanges(saved.value, payload);
    if (appHost === "desktop") {
      const prompts: Partial<AgentdSettings> = {};
      for (const { key } of promptOverrideFields) {
        if (key in edited) prompts[key] = edited[key];
      }
      const promptNames = Object.keys(prompts);
      const summaryKeys = Object.keys(edited).filter(
        (key) =>
          key.startsWith("summary") &&
          key !== "summaryTokenBudget" &&
          key !== "summaryInstructions",
      ) as (keyof AgentdSettings)[];
      if (promptNames.length) {
        const restart = promptNames.some((key) => key !== "summaryInstructions");
        const promptMessage = restart
          ? "Prompts saved. Restart to apply the instruction blocks."
          : "Summary instructions saved and active.";
        const hasOtherPending = Object.keys(edited).some(
          (key) => !promptNames.includes(key) && !summaryKeys.includes(key as keyof AgentdSettings),
        );
        const ok = await persist(
          { ...prompts, settingsRevision: saved.value.settingsRevision },
          promptMessage + (hasOtherPending ? " Other edits are still unsaved." : ""),
          { ...saved.value, ...prompts },
        );
        if (!ok || !summaryKeys.length) return;
        const summary: Partial<AgentdSettings> = Object.fromEntries(
          summaryKeys.map((key) => [key, edited[key]]),
        );
        if ("summaryUrl" in summary || "summaryProvider" in summary) {
          summary.summaryApiKeySecret = payload.summaryApiKeySecret || "";
        }
        const okSummary = await persist(
          { ...summary, settingsRevision: saved.value.settingsRevision },
          promptMessage +
            " Summarization saved and active." +
            (hasOtherPending ? " Other edits are still unsaved." : ""),
          { ...saved.value, ...summary },
        );
        if (!okSummary) return;
        return;
      }
      if (summaryKeys.length) {
        const summary: Partial<AgentdSettings> = Object.fromEntries(
          summaryKeys.map((key) => [key, edited[key]]),
        );
        if ("summaryUrl" in summary || "summaryProvider" in summary) {
          summary.summaryApiKeySecret = payload.summaryApiKeySecret || "";
        }
        const pending = Object.keys(edited).some(
          (key) => !key.startsWith("summary"),
        );
        await persist(
          { ...summary, settingsRevision: saved.value.settingsRevision },
          "Summarization saved and active." +
            (pending ? " Other edits are still unsaved." : ""),
          { ...saved.value, ...summary },
        );
        return;
      }
      const rankingKeys = Object.keys(edited).filter(
        (key) =>
          key.startsWith("rerank") &&
          key !== "rerankApiKey" &&
          key !== "rerankApiHeaders",
      ) as (keyof AgentdSettings)[];
      if (rankingKeys.length) {
        const ranking: Partial<AgentdSettings> = Object.fromEntries(
          rankingKeys.map((key) => [key, edited[key]]),
        );
        if (
          "rerankBaseUrl" in ranking ||
          "rerankPath" in ranking ||
          "rerankApiHeader" in ranking
        )
          ranking.rerankApiKeySecret = payload.rerankApiKeySecret || "";
        const pending = Object.keys(edited).some(
          (key) => !key.startsWith("rerank"),
        );
        await persist(
          { ...ranking, settingsRevision: saved.value.settingsRevision },
          "Reranking saved. Restart to apply changes." +
            (pending ? " Other edits are still unsaved." : ""),
          { ...saved.value, ...ranking },
        );
        return;
      }
      delete edited.summaryTokenBudget;
      if (!Object.keys(edited).length) {
        agentdSuccess.value = "No unsaved changes.";
        return;
      }
      await persist(
        { ...edited, settingsRevision: saved.value.settingsRevision },
        "Settings saved. Restart to apply changes.",
        payload,
      );
      return;
    }
    const changes: Partial<AgentdSettings> =
      Object.keys(edited).length === 1 && "summaryInstructions" in edited
        ? edited
        : { ...payload };
    if (!("summaryInstructions" in edited)) delete changes.summaryInstructions;
    if (sandboxModeSelection.value === savedSandboxModeSelection.value)
      delete changes.sandboxModePending;
    delete changes.serverConfig;
    delete changes.configSource;
    delete changes.configPatch;
    delete changes.providerOptions;
    delete changes.providerRevision;
    delete changes.disconnectPending;
    delete changes.settingsRevision;
    return persist(changes, "Saved", payload);
  }

  return {
    hasDraftChanges,
    agentdSettings,
    agentdLoading,
    agentdSaving,
    agentdLoadError,
    agentdSaveError,
    agentdSuccess,
    savedSandboxModeSelection,
    sandboxModeSelection,
    loadAgentdSettings,
    saveConfigGroup,
    saveMemorySettings,
    executionSaved,
    primaryDisconnected,
    saveAgentdSettings,
  };
}
