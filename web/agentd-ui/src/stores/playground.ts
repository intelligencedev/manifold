import { defineStore } from "pinia";
import { useDatasets } from "./datasets";
import { ref, computed, onScopeDispose } from "vue";
import {
  type Prompt,
  type PromptVersion,
  type ExperimentSpec,
  type Run,
  type RunResult,
  createExperiment,
  deleteExperiment,
  createPrompt,
  deletePrompt,
  createPromptVersion,
  getExperiment,
  getPrompt,
  listExperiments,
  listExperimentRuns,
  listRunResults,
  listPrompts,
  listPromptVersions,
  startExperimentRun,
} from "@/api/playground";

export interface PromptForm {
  name: string;
  description?: string;
  tags: string;
}

export interface PromptVersionForm {
  semver?: string;
  template: string;
  variables?: string;
  guardrails?: string;
}

function isActiveRun(run: Run) {
  return run.status === "pending" || run.status === "running";
}

export const usePlaygroundStore = defineStore("playground", () => {
  const prompts = ref<Prompt[]>([]);
  const promptsLoading = ref(false);
  const promptsError = ref<string | null>(null);
  const promptCache = ref<Record<string, Prompt>>({});
  const promptVersions = ref<Record<string, PromptVersion[]>>({});

  const datasetState = useDatasets();
  const { datasets } = datasetState;

  const experiments = ref<ExperimentSpec[]>([]);
  const experimentsLoading = ref(false);
  const experimentsError = ref<string | null>(null);
  const experimentCache = ref<Record<string, ExperimentSpec>>({});
  const runsByExperiment = ref<Record<string, Run[]>>({});
  const runsLoading = ref<Record<string, boolean>>({});
  const runStarting = ref<Record<string, boolean>>({});
  const runResultsByRun = ref<Record<string, RunResult[]>>({});
  const runResultsLoading = ref<Record<string, boolean>>({});
  const runPollTimers = new Map<string, ReturnType<typeof setTimeout>>();

  const runReads = new Map<string, symbol>();
  onScopeDispose(() => {
    runReads.clear();
    for (const id of runPollTimers.keys()) clearRunPolling(id);
  });
  const promptCount = computed(() => prompts.value.length);
  const datasetCount = computed(() => datasets.value.length);
  const experimentCount = computed(() => experiments.value.length);

  async function loadPrompts(params?: { q?: string; tag?: string }) {
    promptsLoading.value = true;
    promptsError.value = null;
    try {
      prompts.value = await listPrompts(params);
      for (const p of prompts.value) {
        promptCache.value[p.id] = p;
      }
    } catch (err) {
      promptsError.value = extractErr(err, "Failed to load prompts.");
    } finally {
      promptsLoading.value = false;
    }
  }

  async function ensurePrompt(id: string): Promise<Prompt | null> {
    if (promptCache.value[id]) {
      return promptCache.value[id];
    }
    try {
      const prompt = await getPrompt(id);
      promptCache.value[id] = prompt;
      return prompt;
    } catch (err) {
      promptsError.value = extractErr(err, "Failed to load prompt.");
      return null;
    }
  }

  async function loadPromptVersions(promptId: string) {
    try {
      promptVersions.value[promptId] = await listPromptVersions(promptId);
    } catch (err) {
      promptsError.value = extractErr(err, "Failed to load prompt versions.");
    }
  }

  async function addPrompt(payload: PromptForm) {
    const tags = payload.tags
      .split(",")
      .map((t) => t.trim())
      .filter(Boolean);
    const created = await createPrompt({
      name: payload.name,
      description: payload.description,
      tags,
    });
    prompts.value = [created, ...prompts.value];
    promptCache.value[created.id] = created;
  }

  async function removePrompt(id: string) {
    await deletePrompt(id);
    prompts.value = prompts.value.filter((p) => p.id !== id);
    delete promptCache.value[id];
    delete promptVersions.value[id];
  }

  async function addPromptVersion(
    promptId: string,
    payload: PromptVersionForm,
  ) {
    let variables: Record<string, any> | undefined;
    if (payload.variables && payload.variables.trim().length > 0) {
      variables = JSON.parse(payload.variables);
    }
    let guardrails: Record<string, any> | undefined;
    if (payload.guardrails && payload.guardrails.trim().length > 0) {
      guardrails = JSON.parse(payload.guardrails);
    }
    const created = await createPromptVersion(promptId, {
      semver: payload.semver,
      template: payload.template,
      variables,
      guardrails,
    });
    const existing = promptVersions.value[promptId] ?? [];
    promptVersions.value[promptId] = [created, ...existing];
  }

  async function loadExperiments() {
    experimentsLoading.value = true;
    experimentsError.value = null;
    try {
      const items = await listExperiments();
      experiments.value = items;
      for (const exp of items) {
        experimentCache.value[exp.id] = exp;
      }
    } catch (err) {
      experimentsError.value = extractErr(err, "Failed to load experiments.");
    } finally {
      experimentsLoading.value = false;
    }
  }

  async function ensureExperiment(id: string): Promise<ExperimentSpec | null> {
    if (experimentCache.value[id]) {
      return experimentCache.value[id];
    }
    try {
      const spec = await getExperiment(id);
      experimentCache.value[id] = spec;
      return spec;
    } catch (err) {
      experimentsError.value = extractErr(err, "Failed to load experiment.");
      return null;
    }
  }

  async function addExperiment(spec: ExperimentSpec) {
    const created = await createExperiment(spec);
    experiments.value = [created, ...experiments.value];
    experimentCache.value[created.id] = created;
  }

  async function removeExperiment(id: string) {
    await deleteExperiment(id);
    experiments.value = experiments.value.filter((e) => e.id !== id);
    delete experimentCache.value[id];
    clearRunPolling(id);
    runReads.delete(id);
    delete runsLoading.value[id];
    delete runsByExperiment.value[id];
    delete runStarting.value[id];
  }

  async function refreshExperimentRuns(experimentId: string) {
    clearRunPolling(experimentId);
    const read = Symbol();
    runReads.set(experimentId, read);
    runsLoading.value[experimentId] = true;
    try {
      const runs = await listExperimentRuns(experimentId);
      if (runReads.get(experimentId) !== read) return;
      const active = new Set(
        (runsByExperiment.value[experimentId] ?? [])
          .filter(isActiveRun)
          .map((run) => run.id),
      );
      runsByExperiment.value[experimentId] = runs;
      // Results arrive while a run executes, so reread any already loaded.
      await Promise.all(
        runs
          .filter((run) => isActiveRun(run) || active.has(run.id))
          .filter((run) => runResultsByRun.value[run.id])
          .map(async (run) => {
            try {
              runResultsByRun.value[run.id] = await listRunResults(run.id);
            } catch {
              // The next poll or Refresh results tries again.
            }
          }),
      );
      if (runReads.get(experimentId) !== read) return;
      scheduleRunPolling(experimentId);
    } catch {
      if (runReads.get(experimentId) === read)
        experimentsError.value = "Failed to load runs.";
    } finally {
      if (runReads.get(experimentId) === read) {
        runReads.delete(experimentId);
        runsLoading.value[experimentId] = false;
      }
    }
  }

  async function triggerRun(experimentId: string) {
    runStarting.value[experimentId] = true;
    try {
      await startExperimentRun(experimentId);
      await refreshExperimentRuns(experimentId);
    } finally {
      runStarting.value[experimentId] = false;
    }
  }

  function isExperimentRunning(experimentId: string) {
    if (runStarting.value[experimentId]) {
      return true;
    }
    const runs = runsByExperiment.value[experimentId] ?? [];
    return runs.some(isActiveRun);
  }

  async function ensureRunResults(runId: string) {
    if (runResultsByRun.value[runId]) {
      return runResultsByRun.value[runId];
    }
    return refreshRunResults(runId);
  }

  async function refreshRunResults(runId: string) {
    runResultsLoading.value[runId] = true;
    try {
      const results = await listRunResults(runId);
      runResultsByRun.value[runId] = results;
      return results;
    } catch (err) {
      experimentsError.value = extractErr(err, "Failed to load run results.");
      throw err;
    } finally {
      runResultsLoading.value[runId] = false;
    }
  }

  function scheduleRunPolling(experimentId: string) {
    const runs = runsByExperiment.value[experimentId] ?? [];
    const hasActive = runs.some(isActiveRun);
    if (hasActive) {
      clearRunPolling(experimentId);
      const handle = setTimeout(async () => {
        await refreshExperimentRuns(experimentId);
      }, 2000);
      runPollTimers.set(experimentId, handle);
    } else {
      clearRunPolling(experimentId);
    }
  }

  function clearRunPolling(experimentId: string) {
    const handle = runPollTimers.get(experimentId);
    if (handle) {
      clearTimeout(handle);
      runPollTimers.delete(experimentId);
    }
  }

  function extractErr(err: unknown, fallback: string): string {
    if (!err || typeof err !== "object") {
      return fallback;
    }
    const response = "response" in err ? err.response : undefined;
    if (response && typeof response === "object" && "data" in response) {
      const data = response.data;
      if (
        data &&
        typeof data === "object" &&
        "error" in data &&
        typeof data.error === "string"
      ) {
        return data.error;
      }
    }
    if ("message" in err && typeof err.message === "string") {
      return err.message;
    }
    return fallback;
  }

  return {
    // state
    prompts,
    promptsLoading,
    promptsError,
    promptVersions,
    ...datasetState,
    experiments,
    experimentsLoading,
    experimentsError,
    runsByExperiment,
    runsLoading,
    runStarting,
    runResultsByRun,
    runResultsLoading,
    promptCount,
    datasetCount,
    experimentCount,
    // actions
    loadPrompts,
    ensurePrompt,
    loadPromptVersions,
    addPrompt,
    removePrompt,
    addPromptVersion,
    loadExperiments,
    ensureExperiment,
    addExperiment,
    removeExperiment,
    refreshExperimentRuns,
    triggerRun,
    isExperimentRunning,
    ensureRunResults,
    refreshRunResults,
    clearRunPolling,
  };
});
