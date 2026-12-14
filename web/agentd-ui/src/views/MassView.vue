<template>
  <section
    class="native-view flex h-full min-h-0 flex-col gap-3 overflow-hidden"
  >
    <header
      class="flex items-end justify-between gap-4 border-b border-border/70 pb-3"
    >
      <div class="min-w-0">
        <p
          class="text-xs font-semibold uppercase tracking-[0.14em] text-subtle-foreground"
        >
          Multi-Agent Self-Supervision
        </p>
        <h1 class="mt-1 text-2xl font-semibold leading-tight text-foreground">
          MASS studies
        </h1>
      </div>
      <div class="flex items-center gap-2">
        <button
          class="min-h-[38px] rounded-md border border-border px-3 text-sm font-semibold transition hover:bg-surface-muted disabled:opacity-50"
          type="button"
          :disabled="loadingList"
          @click="() => loadStudies()"
        >
          Refresh
        </button>
        <button
          class="min-h-[38px] rounded-md bg-accent px-4 text-sm font-semibold text-accent-foreground transition hover:bg-accent/90"
          type="button"
          @click="showCreate = true"
        >
          New study
        </button>
      </div>
    </header>

    <p v-if="loadError" role="alert" class="text-sm text-destructive">
      {{ loadError }}
    </p>
    <MassStudyForm
      v-if="showCreate && defaults"
      :specialists="specialistNames"
      :defaults="defaults.config"
      :busy="creating"
      @create="createStudy"
      @cancel="showCreate = false"
    />

    <div
      class="grid min-h-0 flex-1 grid-cols-[minmax(320px,0.8fr)_minmax(560px,1.4fr)] gap-3 overflow-hidden"
    >
      <aside
        class="min-h-0 overflow-hidden rounded-lg border border-border/70 bg-surface"
      >
        <div
          class="flex items-center justify-between border-b border-border/70 px-3 py-2"
        >
          <h2 class="text-sm font-semibold">Studies</h2>
          <span class="text-xs text-subtle-foreground">{{
            studies.length
          }}</span>
        </div>
        <div class="h-full min-h-0 overflow-y-auto pb-10">
          <button
            v-for="study in studies"
            :key="study.id"
            type="button"
            class="block w-full border-b border-border/50 px-3 py-3 text-left transition hover:bg-surface-muted/70"
            :class="
              selected?.study.id === study.id ? 'bg-surface-muted/80' : ''
            "
            @click="selectStudy(study.id)"
          >
            <div class="flex items-center justify-between gap-3">
              <span class="truncate text-sm font-medium text-foreground">
                {{ study.id }}
              </span>
              <span
                v-if="study.regressionFlag"
                class="shrink-0 rounded bg-destructive/15 px-2 py-0.5 text-xs font-semibold text-destructive"
                >regression</span
              >
            </div>
            <div class="mt-1 truncate text-xs text-subtle-foreground">
              {{ study.task?.prompt }}
            </div>
            <div
              class="mt-2 flex items-center gap-2 text-xs text-subtle-foreground"
            >
              <span>gen {{ study.generation }}</span>
              <span>iter {{ study.iteration }}</span>
              <span>{{ study.budget?.spentTokens ?? 0 }} tokens</span>
            </div>
          </button>
          <p
            v-if="!loadingList && studies.length === 0"
            class="px-3 py-8 text-sm text-subtle-foreground"
          >
            No studies yet. Create one to start a self-supervision loop.
          </p>
        </div>
      </aside>

      <main class="flex min-h-0 flex-col gap-3 overflow-y-auto pb-10">
        <template v-if="selected">
          <section class="rounded-lg border border-border/70 bg-surface p-4">
            <div class="flex items-start justify-between gap-4">
              <div class="min-w-0">
                <p
                  class="text-xs font-semibold uppercase tracking-[0.14em] text-subtle-foreground"
                >
                  Study
                </p>
                <h2 class="mt-1 text-lg font-semibold text-foreground">
                  {{ selected.study.id }}
                </h2>
                <p class="mt-2 text-sm text-subtle-foreground">
                  {{ selected.study.task?.prompt }}
                </p>
              </div>
              <div v-if="selected.running" class="shrink-0 text-right">
                <span
                  class="rounded bg-accent/15 px-2 py-1 text-xs font-semibold text-accent"
                >
                  running {{ selected.running }}…
                </span>
              </div>
            </div>

            <div class="mt-4 grid grid-cols-4 gap-2 text-sm">
              <div class="rounded-md bg-background/80 p-3">
                <p class="text-xs text-subtle-foreground">Iterations</p>
                <p class="mt-1 font-semibold">
                  {{ selected.report.iterations }}
                </p>
              </div>
              <div class="rounded-md bg-background/80 p-3">
                <p class="text-xs text-subtle-foreground">Champion wins</p>
                <p class="mt-1 font-semibold">
                  {{ selected.report.championWins }}
                </p>
              </div>
              <div class="rounded-md bg-background/80 p-3">
                <p class="text-xs text-subtle-foreground">Judge agreement</p>
                <p class="mt-1 font-semibold">
                  {{ percent(selected.report.judgeAgreement) }}
                </p>
              </div>
              <div class="rounded-md bg-background/80 p-3">
                <p class="text-xs text-subtle-foreground">Tokens spent</p>
                <p class="mt-1 font-semibold">
                  {{ selected.report.budgetSpentTokens }}
                </p>
              </div>
              <div class="rounded-md bg-background/80 p-3">
                <p class="text-xs text-subtle-foreground">Collected runs</p>
                <p class="mt-1 font-semibold">
                  {{ selected.report.collectedRuns }}
                </p>
              </div>
              <div class="rounded-md bg-background/80 p-3">
                <p class="text-xs text-subtle-foreground">Tokens / run (avg)</p>
                <p class="mt-1 font-semibold">
                  {{ selected.report.tokensPerRunAvg }}
                </p>
              </div>
              <div class="rounded-md bg-background/80 p-3">
                <p class="text-xs text-subtle-foreground">Regression</p>
                <p
                  class="mt-1 font-semibold"
                  :class="
                    selected.report.regressionFlag ? 'text-destructive' : ''
                  "
                >
                  {{ selected.report.regressionFlag ? "flagged" : "clear" }}
                </p>
              </div>
              <div class="rounded-md bg-background/80 p-3">
                <p class="text-xs text-subtle-foreground">Generation</p>
                <p class="mt-1 font-semibold">
                  {{ selected.study.generation }}
                </p>
              </div>
            </div>

            <div class="mt-4">
              <h3 class="text-sm font-semibold text-foreground">
                Pipeline stages
              </h3>
              <div class="mt-2 flex flex-wrap gap-2">
                <button
                  v-for="phase in phases"
                  :key="phase"
                  class="rounded-md border border-border px-3 py-2 text-sm font-semibold transition hover:bg-surface-muted disabled:opacity-50"
                  type="button"
                  :disabled="!!selected.running || advancing"
                  @click="runPhase(phase)"
                >
                  {{ phase }}
                </button>
              </div>
              <p
                v-if="!selected.running && selected.lastError"
                role="alert"
                class="mt-2 text-sm text-destructive"
              >
                {{ selected.lastError }}
              </p>
              <p
                v-else-if="!selected.running && selected.lastPhase"
                role="status"
                aria-label="Stage result"
                class="mt-2 text-xs text-subtle-foreground"
              >
                <strong>{{ selected.lastPhase }}</strong> · {{ stageSummary }}
              </p>
            </div>

            <div
              v-if="selected.manifest"
              class="mt-4 rounded-md bg-background/80 p-3 text-sm"
            >
              <h3 class="text-sm font-semibold text-foreground">
                Export manifest
              </h3>
              <div
                class="mt-2 grid grid-cols-3 gap-2 text-xs text-subtle-foreground"
              >
                <span>train: {{ selected.manifest.trainExamples }}</span>
                <span>val: {{ selected.manifest.valExamples }}</span>
                <span>train tokens: {{ selected.manifest.trainTokens }}</span>
                <span>generation: {{ selected.manifest.generation }}</span>
                <span class="truncate"
                  >hash: {{ selected.manifest.workflowHash }}</span
                >
                <span>{{
                  new Date(selected.manifest.exportedAt).toLocaleString()
                }}</span>
              </div>
            </div>
          </section>

          <MassDecisionPanel
            :key="selected.study.id"
            :study-id="selected.study.id"
            :config="selected.study.decision"
            :running="!!selected.running"
            @saved="selectStudy(selected.study.id)"
          />

          <section
            v-if="selected.study.champion"
            class="rounded-lg border border-border/70 bg-surface p-4"
          >
            <h3 class="text-sm font-semibold text-foreground">
              Champion workflow
              <span class="ml-2 text-xs font-normal text-subtle-foreground">
                v{{ selected.study.champion.version ?? 1 }}
              </span>
            </h3>
            <div
              v-for="role in selected.study.champion.roles"
              :key="role.name"
              class="mt-3 rounded-md border border-border/60 bg-background/60 p-3"
            >
              <div class="flex items-center justify-between">
                <span class="text-sm font-semibold text-foreground">{{
                  role.name
                }}</span>
                <span class="text-xs text-subtle-foreground">
                  {{ (role.contracts ?? []).length }} contract(s)
                </span>
              </div>
              <p class="mt-1 text-xs text-subtle-foreground">
                {{ role.instruction }}
              </p>
              <div
                v-for="check in role.contracts ?? []"
                :key="check.name"
                class="mt-1 flex items-center gap-2 text-xs text-subtle-foreground"
              >
                <span
                  class="rounded px-1.5 py-0.5 font-semibold"
                  :class="
                    check.required
                      ? 'bg-accent/15 text-accent'
                      : 'bg-background text-subtle-foreground'
                  "
                  >{{ check.kind }}</span
                >
                <span>{{ check.name }}</span>
                <span v-if="check.description">— {{ check.description }}</span>
              </div>
            </div>
            <div
              v-if="selected.study.champion.hops?.length"
              class="mt-3 flex flex-wrap items-center gap-2 text-xs text-subtle-foreground"
            >
              <span class="font-semibold">Hops:</span>
              <span
                v-for="(hop, idx) in selected.study.champion.hops"
                :key="idx"
                class="rounded bg-background px-2 py-1"
              >
                {{ hop.from }} → {{ hop.to }}
              </span>
            </div>
          </section>

          <section class="rounded-lg border border-border/70 bg-surface p-4">
            <h3 class="text-sm font-semibold text-foreground">
              Iteration feedback
            </h3>
            <div
              v-for="fb in selected.study.feedback ?? []"
              :key="fb.iteration"
              class="mt-3 rounded-md border border-border/60 bg-background/60 p-3"
            >
              <div class="flex items-center justify-between text-sm">
                <span class="font-semibold text-foreground">
                  Iteration {{ fb.iteration }}
                </span>
                <span
                  class="rounded px-2 py-0.5 text-xs font-semibold"
                  :class="winnerClass(fb.winner)"
                >
                  {{
                    fb.winner === "A"
                      ? "candidate won"
                      : fb.winner === "B"
                        ? "champion held"
                        : "tie"
                  }}
                </span>
              </div>
              <p
                v-if="fb.rationale"
                class="mt-1 text-xs text-subtle-foreground"
              >
                {{ fb.rationale }}
              </p>
              <p
                v-if="fb.failedContracts?.length"
                class="mt-1 text-xs font-semibold text-destructive"
              >
                Failed contracts: {{ fb.failedContracts.join(", ") }}
              </p>
              <p class="mt-1 text-xs text-subtle-foreground">
                candidate {{ fb.candidateHash }}
              </p>
            </div>
            <p
              v-if="!(selected.study.feedback ?? []).length"
              class="mt-2 text-sm text-subtle-foreground"
            >
              No search iterations yet — run the search stage.
            </p>
          </section>
        </template>
        <p v-else class="px-3 py-8 text-sm text-subtle-foreground">
          Select a study to inspect its loop state.
        </p>
      </main>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import MassDecisionPanel from "@/components/mass/MassDecisionPanel.vue";
import MassStudyForm from "@/components/mass/MassStudyForm.vue";
import { alertDialog } from "@/composables/dialogs";
import {
  advanceMassStudy,
  createMassStudy,
  fetchMassDefaults,
  fetchMassStudy,
  listMassStudies,
  type MassCreateStudyRequest,
  type MassDefaults,
  type MassStudy,
  type MassStudyDetail,
} from "@/api/mass";
import { listSpecialists } from "@/api/client";

const studies = ref<MassStudy[]>([]);
const selected = ref<MassStudyDetail | null>(null);
const defaults = ref<MassDefaults | null>(null);
const specialistNames = ref<string[]>([]);
const loadingList = ref(false);
const creating = ref(false);
const advancing = ref(false);
const showCreate = ref(false);
const loadError = ref("");
let detailVersion = 0;
let listVersion = 0;
let disposed = false;
let pollTimer: ReturnType<typeof setTimeout> | null = null;

const phases = computed(
  () =>
    defaults.value?.phases ?? [
      "plan",
      "search",
      "collect",
      "rank",
      "select",
      "render",
      "export",
      "report",
    ],
);

// Keep model responses, prompts and generated examples out of status messages.
const stageSummary = computed(() => {
  const detail = selected.value;
  const value = detail?.lastResult;
  if (!detail || !value || typeof value !== "object") return "Complete";
  if (Array.isArray(value)) {
    if (detail.lastPhase === "collect") return `${value.length} runs collected`;
    if (detail.lastPhase === "rank") return `${value.length} pairs compared`;
    return "Complete";
  }
  const fields = value as Record<string, unknown>;
  const count = (key: string) => {
    const field = fields[key];
    if (Array.isArray(field)) return field.length;
    return typeof field === "number" &&
      Number.isSafeInteger(field) &&
      field >= 0
      ? field
      : "—";
  };
  switch (detail.lastPhase) {
    case "plan":
      return `Estimate only. No model calls. ${count("searchRuns")} search runs, ${count("searchComparisons")} search comparisons, ${count("collectRuns")} collection runs and ${count("rankPairs")} ranking pairs. Target split of ${count("selectedTrain")} training and ${count("selectedVal")} validation runs.`;
    case "select":
      return `${count("train")} training and ${count("val")} validation runs`;
    case "render":
      return `${count("train")} training and ${count("val")} validation examples`;
    case "export":
      return `Saved ${count("trainExamples")} training and ${count("valExamples")} validation examples`;
    case "report":
      return `${count("collectedRuns")} runs in this study`;
    default:
      return "Complete";
  }
});

const route = useRoute();

onMounted(async () => {
  const fromRoute = String(route.params.studyId ?? "");
  await Promise.all([
    loadStudies(fromRoute),
    loadDefaults(),
    loadSpecialists(),
  ]);
});

onBeforeUnmount(() => {
  disposed = true;
  stopPolling();
});

async function loadStudies(preferredId?: string) {
  const version = ++listVersion;
  const selection = detailVersion;
  loadingList.value = true;
  loadError.value = "";
  try {
    const next = await listMassStudies();
    if (disposed || version !== listVersion) return;
    studies.value = next;
    if (selection !== detailVersion) return;
    const target =
      preferredId && studies.value.some((s) => s.id === preferredId)
        ? preferredId
        : (selected.value?.study.id ?? studies.value[0]?.id);
    if (target) {
      await selectStudy(target);
    }
  } catch {
    if (version === listVersion)
      loadError.value =
        "Could not read the study list. Check storage and refresh.";
  } finally {
    if (version === listVersion) loadingList.value = false;
  }
}

async function loadDefaults() {
  try {
    defaults.value = await fetchMassDefaults();
  } catch {
    defaults.value = null;
  }
}

async function loadSpecialists() {
  try {
    specialistNames.value = (await listSpecialists())
      .filter((sp) => !sp.paused)
      .map((sp) => sp.name);
  } catch {
    specialistNames.value = [];
  }
}

async function selectStudy(id: string) {
  if (disposed) return;
  const version = ++detailVersion;
  stopPolling();
  loadError.value = "";
  try {
    const next = await fetchMassStudy(id);
    if (disposed || version !== detailVersion) return;
    selected.value = next;
    studies.value = studies.value.map((study) =>
      study.id === id ? next.study : study,
    );
    if (next.running) pollTimer = setTimeout(() => void selectStudy(id), 3000);
  } catch {
    if (version === detailVersion)
      loadError.value = "Could not read the study. Refresh to retry.";
  }
}

async function createStudy(req: MassCreateStudyRequest) {
  creating.value = true;
  try {
    await createMassStudy(req);
    showCreate.value = false;
    await loadStudies(req.id);
  } catch (e: any) {
    await alertDialog(
      e?.response?.data || e?.message || "Failed to create study",
    );
  } finally {
    creating.value = false;
  }
}

async function runPhase(phase: string) {
  if (!selected.value || selected.value.running || advancing.value) return;
  const id = selected.value.study.id;
  const version = detailVersion;
  advancing.value = true;
  try {
    await advanceMassStudy(id, phase);
    if (version === detailVersion) await selectStudy(id);
  } catch (e: any) {
    await alertDialog(
      e?.response?.data || e?.message || `Failed to run ${phase}`,
    );
  } finally {
    advancing.value = false;
  }
}

function stopPolling() {
  if (pollTimer) {
    clearTimeout(pollTimer);
    pollTimer = null;
  }
}

function percent(value: number) {
  return `${Math.round((value || 0) * 100)}%`;
}

function winnerClass(winner: string) {
  if (winner === "A") return "bg-accent/15 text-accent";
  if (winner === "B") return "bg-background text-subtle-foreground";
  return "bg-surface-muted text-subtle-foreground";
}
</script>
