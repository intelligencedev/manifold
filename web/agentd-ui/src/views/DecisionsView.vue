<template>
  <section class="native-view flex h-full min-h-0 flex-col overflow-hidden">
    <header
      class="flex flex-wrap items-center justify-between gap-3 border-b border-border pb-4"
    >
      <div>
        <p
          class="font-mono text-[10px] uppercase tracking-[0.16em] text-subtle-foreground"
        >
          Model lab
        </p>
        <h1 class="mt-1 text-2xl font-semibold">Decisions</h1>
        <p class="mt-1 text-sm text-muted-foreground">
          Turn the same input into choices, probabilities, and scores.
        </p>
      </div>
      <div class="flex items-center gap-2">
        <AppButton v-if="running" variant="ghost" @click="cancelRun"
          >Cancel</AppButton
        >
        <AppButton
          variant="accent"
          :loading="running"
          :disabled="Boolean(validationError) || !endpoint"
          @click="execute"
          >{{ running ? "Deciding…" : "Run decision" }}</AppButton
        >
      </div>
    </header>

    <div class="min-h-0 flex-1 overflow-auto pt-4">
      <div
        class="mb-4 grid gap-3 rounded-3 border border-border bg-surface p-4 md:grid-cols-2 xl:grid-cols-[180px_1fr_200px_180px]"
      >
        <label class="text-xs text-muted-foreground"
          >Protocol
          <select
            v-model="protocol"
            aria-label="Protocol"
            class="mt-1.5 block w-full rounded-3 border border-border bg-input px-3 py-2 text-sm text-foreground"
            @change="selectProtocol"
          >
            <option value="systemone">d3 / System One</option>
            <option value="openai">OpenAI Decisions</option>
          </select>
        </label>
        <label class="text-xs text-muted-foreground"
          >Decision endpoint
          <input
            v-model="endpoint"
            type="url"
            placeholder="Full endpoint URL"
            class="mt-1.5 block w-full rounded-3 border border-border bg-input px-3 py-2 font-mono text-xs text-foreground"
          />
        </label>
        <label class="text-xs text-muted-foreground"
          >Model
          <input
            v-model="model"
            placeholder="Model ID"
            class="mt-1.5 block w-full rounded-3 border border-border bg-input px-3 py-2 font-mono text-xs text-foreground"
          />
        </label>
        <label class="text-xs text-muted-foreground"
          >API key secret
          <select
            v-model="secret"
            aria-label="API key secret"
            class="mt-1.5 block w-full rounded-3 border border-border bg-input px-3 py-2 text-sm text-foreground"
          >
            <option value="">None</option>
            <option v-for="s in secrets" :key="s.name" :value="s.name">
              {{ s.name }}
            </option>
          </select>
        </label>
        <p class="text-xs text-subtle-foreground md:col-span-2 xl:col-span-4">
          Requests run through Manifold. Loopback addresses refer to the
          Manifold host. Manage credentials in
          <RouterLink :to="{ name: 'settings' }" class="text-accent underline"
            >Settings → Secrets</RouterLink
          >.
          {{
            protocol === "systemone"
              ? "Local Core ML: 4,096 tokens per question; image and video requests are separate."
              : "OpenAI: text and images. Choose a model enabled for Decisions on your account."
          }}
        </p>
        <p
          v-if="defaultsError || secretsError"
          role="alert"
          class="text-xs text-warning md:col-span-2 xl:col-span-4"
        >
          {{
            defaultsError
              ? "Could not load endpoint presets. Check that the updated Manifold backend is running."
              : "Could not load secrets. Local endpoints can still run without credentials."
          }}
        </p>
      </div>

      <div
        class="mb-4 flex flex-wrap items-center gap-2 font-mono text-[10px] uppercase tracking-wider text-subtle-foreground"
        aria-label="Decision workflow"
      >
        <span>01 Input</span><span aria-hidden="true">→</span
        ><span>02 Questions</span><span aria-hidden="true">→</span
        ><span>03 Model decision</span><span aria-hidden="true">→</span
        ><span>04 Application data</span>
      </div>

      <div class="grid grid-cols-1 items-start gap-5 xl:grid-cols-2">
        <div class="min-w-0 space-y-4">
          <div class="rounded-3 border border-border bg-surface p-4">
            <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
              <h2 class="text-sm font-semibold">Input</h2>
              <label
                class="flex items-center gap-2 text-xs text-muted-foreground"
                >Example
                <select
                  v-model="example"
                  aria-label="Example"
                  class="rounded-3 border border-border bg-input px-2 py-1.5 text-foreground"
                  @change="loadExample"
                >
                  <option
                    v-for="e in decisionExamples"
                    :key="e.id"
                    :value="e.id"
                  >
                    {{ e.label }}
                  </option>
                </select>
              </label>
            </div>
            <label
              for="decision-state"
              class="mb-1.5 block text-xs text-muted-foreground"
              >State / context shared by every question</label
            >
            <textarea
              id="decision-state"
              v-model="state"
              rows="5"
              class="w-full resize-y rounded-3 border border-border bg-input p-3 text-sm leading-relaxed"
              placeholder="Paste a task, customer message, document excerpt, or JSON…"
            />
            <div class="mt-3 flex flex-wrap items-center gap-2">
              <AppButton
                size="xs"
                variant="ghost"
                :disabled="readingMedia"
                @click="fileInput?.click()"
                >{{
                  readingMedia ? "Reading attachment…" : "+ Attach media"
                }}</AppButton
              >
              <span class="text-xs text-subtle-foreground"
                >{{
                  protocol === "openai" ? "PNG, JPEG, WebP" : "Images or video"
                }}
                · 12 MB total</span
              >
              <input
                ref="fileInput"
                type="file"
                multiple
                class="hidden"
                :accept="
                  protocol === 'openai'
                    ? 'image/png,image/jpeg,image/webp'
                    : 'image/png,image/jpeg,image/webp,video/mp4,video/webm,video/quicktime,video/x-matroska'
                "
                @change="attachMedia"
              />
            </div>
            <div v-if="media.length" class="mt-3 flex flex-wrap gap-2">
              <div
                v-for="m in media"
                :key="m.id"
                class="flex max-w-full items-center gap-2 rounded-3 border border-border bg-muted px-2 py-1"
              >
                <img
                  v-if="m.type === 'image'"
                  :src="m.data"
                  :alt="m.name"
                  class="h-8 w-8 rounded-2 object-cover"
                />
                <span class="truncate text-xs">{{ m.name }}</span
                ><AppButton
                  size="xs"
                  variant="ghost"
                  :aria-label="`Remove ${m.name}`"
                  @click="media = media.filter((item) => item.id !== m.id)"
                  >×</AppButton
                >
              </div>
            </div>
          </div>
          <div class="flex items-center justify-between">
            <h2 class="text-sm font-semibold">
              Questions
              <span class="ml-1 text-muted-foreground">{{
                questions.length
              }}</span>
            </h2>
            <AppButton
              size="xs"
              variant="ghost"
              :disabled="questions.length >= 64"
              @click="
                questions.push({
                  ...newQuestion(),
                  name: `question_${questions.length + 1}`,
                })
              "
              >+ Add question</AppButton
            >
          </div>
          <DecisionQuestionEditor
            v-for="(question, index) in questions"
            :key="question.id"
            :question="question"
            :index="index"
            @update="questions[index] = $event"
            @remove="questions.splice(index, 1)"
          />
          <p
            v-if="validationError"
            role="status"
            class="rounded-3 border border-warning/30 bg-warning/5 p-3 text-sm text-warning"
          >
            {{ validationError }}
          </p>
        </div>

        <div class="min-w-0 space-y-4 xl:sticky xl:top-0">
          <div
            class="overflow-hidden rounded-3 border border-border bg-surface"
          >
            <div
              class="flex items-center justify-between border-b border-border px-4 py-3"
            >
              <h2 class="text-sm font-semibold">Request preview</h2>
              <AppButton
                size="xs"
                variant="ghost"
                :disabled="!payload"
                @click="copyPayload"
                >{{ copied ? "Copied" : "Copy JSON" }}</AppButton
              >
            </div>
            <div
              class="border-b border-border bg-muted px-4 py-2 font-mono text-[11px] text-subtle-foreground"
            >
              <span class="mr-2 text-accent">POST</span
              >{{ protocol === "openai" ? "/v1/decisions" : "/v1/systemone" }}
            </div>
            <pre
              class="max-h-64 overflow-auto p-4 font-mono text-[11px] leading-relaxed text-muted-foreground"
              data-testid="decision-request"
              >{{ payload ? decisionJSON(payload) : validationError }}</pre
            >
            <p
              v-if="media.length"
              class="border-t border-border px-4 py-2 text-[10px] text-subtle-foreground"
            >
              Base64 is abbreviated here. Copy JSON includes the complete
              payload.
            </p>
          </div>

          <div
            class="overflow-hidden rounded-3 border border-border bg-surface"
            aria-live="polite"
          >
            <div
              class="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-3"
            >
              <h2 class="text-sm font-semibold">Output</h2>
              <div
                v-if="lastRun"
                class="flex items-center gap-2 font-mono text-[10px] text-muted-foreground"
              >
                <span
                  :class="
                    lastRun.response.status >= 400
                      ? 'text-warning'
                      : 'text-success'
                  "
                  >HTTP {{ lastRun.response.status }}</span
                ><span>{{ Math.round(lastRun.response.elapsedMs) }} ms</span
                ><span v-if="usage.input_tokens !== undefined"
                  >{{ usage.input_tokens }} tokens in</span
                >
              </div>
            </div>
            <p
              v-if="error"
              role="alert"
              class="m-4 rounded-3 border border-warning/30 bg-warning/5 p-3 text-sm text-warning"
            >
              {{ error }}
            </p>
            <div v-if="!lastRun" class="px-6 py-12 text-center">
              <p class="text-sm font-medium">
                {{
                  running
                    ? "Waiting for the endpoint…"
                    : "Your decisions will appear here"
                }}
              </p>
              <p
                class="mx-auto mt-2 max-w-sm text-xs leading-relaxed text-muted-foreground"
              >
                Run the example to see a selected route, a yes/no probability,
                and an ordered score. Each answer is data your application can
                use.
              </p>
            </div>
            <template v-else>
              <div
                class="flex gap-1 border-b border-border px-3 py-2"
                aria-label="Output display"
              >
                <AppButton
                  v-for="tab in outputTabs"
                  :key="tab.id"
                  size="xs"
                  variant="ghost"
                  :pressed="outputTab === tab.id"
                  @click="outputTab = tab.id"
                  >{{ tab.label }}</AppButton
                >
              </div>
              <p
                class="border-b border-border px-4 py-2 text-[11px] text-subtle-foreground"
              >
                {{ lastRun.model }} · {{ lastRun.time
                }}<span v-if="isStale" class="ml-2 text-warning"
                  >Inputs changed since this run</span
                >
              </p>
              <div v-if="outputTab === 'answers'" class="space-y-3 p-4">
                <p
                  v-if="
                    lastRun.response.status < 200 ||
                    lastRun.response.status >= 300
                  "
                  class="text-sm text-warning"
                >
                  The endpoint returned HTTP {{ lastRun.response.status }}. Open
                  Raw response for its error details.
                </p>
                <p v-else-if="!answers.length" class="text-sm text-warning">
                  No recognized answers in this response. Inspect the raw
                  response and protocol.
                </p>
                <DecisionAnswerCard
                  v-for="(answer, i) in answers"
                  :key="`${answer.name}-${i}`"
                  :answer="answer"
                />
                <div
                  v-if="answers.length"
                  class="rounded-3 border border-dashed border-border p-3"
                >
                  <h3 class="text-xs font-semibold">Application data</h3>
                  <p class="mt-1 text-xs leading-relaxed text-muted-foreground">
                    Use a choice to select a branch, a true probability to apply
                    a threshold, or a score to rank work. This playground does
                    not execute actions.
                  </p>
                </div>
              </div>
              <pre
                v-else
                class="max-h-[600px] overflow-auto p-4 font-mono text-[11px] leading-relaxed text-muted-foreground"
                data-testid="decision-output-json"
                >{{
                  decisionJSON(
                    outputTab === "raw"
                      ? lastRun.response.body
                      : lastRun.payload,
                  )
                }}</pre
              >
            </template>
          </div>
        </div>
      </div>
      <p class="pb-4 pt-5 text-xs text-subtle-foreground">
        Requests and results stay in this view until you leave. Endpoint
        requests may send your input to the selected provider.
        <a
          href="https://developers.openai.com/api/reference/typescript/resources/decisions/methods/create"
          target="_blank"
          rel="noopener noreferrer"
          class="underline"
          >OpenAI Decisions reference</a
        >
      </p>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import { useMutation, useQuery } from "@tanstack/vue-query";
import { isAxiosError } from "axios";
import AppButton from "@/components/ui/AppButton.vue";
import DecisionQuestionEditor from "@/components/decisions/DecisionQuestionEditor.vue";
import DecisionAnswerCard from "@/components/decisions/DecisionAnswerCard.vue";
import {
  getDecisionDefaults,
  runDecision,
  type DecisionProtocol,
  type DecisionResponse,
  type DecisionRun,
} from "@/api/decisions";
import { listNamedSecrets } from "@/api/secrets";
import {
  buildDecisionPayload,
  decisionExamples,
  decisionJSON,
  newQuestion,
  normalizeDecisionAnswers,
  record,
  type DecisionQuestion,
  type DecisionMedia,
} from "@/lib/decisions";

const protocol = ref<DecisionProtocol>("systemone");
const endpoint = ref("");
const model = ref("");
const secret = ref("");
const state = ref("");
const questions = ref<DecisionQuestion[]>([]);
const media = ref<DecisionMedia[]>([]);
const example = ref("routing");
const error = ref("");
const copied = ref(false);
const readingMedia = ref(false);
const fileInput = ref<HTMLInputElement>();
const { data: defaults, isError: defaultsError, isFetchedAfterMount } = useQuery({
  queryKey: ["decision-defaults"],
  queryFn: getDecisionDefaults,
  retry: false,
});
const { data: secrets, isError: secretsError } = useQuery({
  queryKey: ["named-secrets"],
  queryFn: listNamedSecrets,
  retry: false,
});
let initialized = false;
watch(
  [defaults, isFetchedAfterMount],
  ([value, fresh]) => {
    if (fresh && value?.length && !initialized) {
      initialized = true;
      if (!endpoint.value && !model.value) {
        protocol.value = value[0].protocol;
        selectProtocol();
      }
    }
  },
  { immediate: true },
);
function selectProtocol() {
  const preset = defaults.value?.find((d) => d.protocol === protocol.value);
  endpoint.value = preset?.endpoint ?? "";
  model.value = preset?.model ?? "";
  secret.value = ""; // Do not carry a provider credential to a different endpoint.
}
watch(endpoint, () => {
  secret.value = "";
});
function loadExample() {
  const preset =
    decisionExamples.find((e) => e.id === example.value) ?? decisionExamples[0];
  state.value = preset.state;
  questions.value = preset.questions.map((q) => ({
    ...q,
    id: crypto.randomUUID(),
    options: q.options.map((o) => ({ ...o })),
  }));
  media.value = [];
  error.value = "";
}
loadExample();
const built = computed(() => {
  try {
    return {
      payload: buildDecisionPayload({
        protocol: protocol.value,
        model: model.value,
        state: state.value,
        questions: questions.value,
        media: media.value,
      }),
      error: "",
    };
  } catch (e) {
    return {
      payload: null,
      error: e instanceof Error ? e.message : "Invalid input",
    };
  }
});
const payload = computed(() => built.value.payload);
const validationError = computed(() => built.value.error);
const signature = computed(() =>
  JSON.stringify([protocol.value, endpoint.value, secret.value, payload.value]),
);
const lastRun = ref<{
  model: string;
  time: string;
  signature: string;
  payload: Record<string, unknown>;
  response: DecisionResponse;
}>();
const isStale = computed(
  () => lastRun.value && lastRun.value.signature !== signature.value,
);
const answers = computed(() =>
  normalizeDecisionAnswers(lastRun.value?.response.body),
);
const usage = computed(() =>
  record(record(lastRun.value?.response.body).usage),
);
const outputTabs = [
  { id: "answers", label: "Answers" },
  { id: "raw", label: "Raw response" },
  { id: "sent", label: "Sent request" },
] as const;
const outputTab = ref<"answers" | "raw" | "sent">("answers");
let controller: AbortController | undefined;
let copyTimer: ReturnType<typeof setTimeout> | undefined;
const { mutateAsync, isPending: running } = useMutation({
  mutationFn: ({
    request,
    signal,
  }: {
    request: DecisionRun;
    signal: AbortSignal;
  }) => runDecision(request, signal),
  retry: false,
  gcTime: 0,
});
async function execute() {
  if (!payload.value || running.value || readingMedia.value) return;
  const sentPayload = JSON.parse(JSON.stringify(payload.value)) as Record<
    string,
    unknown
  >;
  const sentSignature = signature.value;
  const sentModel = model.value;
  const request = {
    protocol: protocol.value,
    endpoint: endpoint.value.trim(),
    apiKeySecret: secret.value || undefined,
    payload: sentPayload,
  };
  controller = new AbortController();
  error.value = "";
  try {
    const response = await mutateAsync({ request, signal: controller.signal });
    lastRun.value = {
      model: sentModel,
      time: new Date().toLocaleTimeString(),
      signature: sentSignature,
      payload: sentPayload,
      response,
    };
    outputTab.value =
      response.status >= 200 && response.status < 300 ? "answers" : "raw";
  } catch (e) {
    if (controller.signal.aborted)
      error.value =
        "Request cancelled. The endpoint may already have processed it.";
    else if (isAxiosError(e))
      error.value =
        typeof e.response?.data === "string" ? e.response.data : e.message;
    else
      error.value = e instanceof Error ? e.message : "Decision request failed.";
  }
}
function cancelRun() {
  controller?.abort();
}
async function copyPayload() {
  try {
    await navigator.clipboard.writeText(JSON.stringify(payload.value, null, 2));
    copied.value = true;
    clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copied.value = false;
    }, 2000);
  } catch {
    error.value =
      "Clipboard is unavailable. Select the request preview to copy it.";
  }
}
async function attachMedia(event: Event) {
  const input = event.target as HTMLInputElement;
  const files = Array.from(input.files ?? []);
  input.value = "";
  const allowed = [
    "image/png",
    "image/jpeg",
    "image/webp",
    ...(protocol.value === "systemone"
      ? ["video/mp4", "video/webm", "video/quicktime", "video/x-matroska"]
      : []),
  ];
  if (files.some((f) => !allowed.includes(f.type))) {
    error.value = "Choose a supported image or video format for this protocol.";
    return;
  }
  if (
    files.reduce((n, f) => n + f.size, 0) +
      media.value.reduce((n, m) => n + m.data.length * 0.75, 0) >
    12 * 1024 * 1024
  ) {
    error.value = "Attachments must total 12 MB or less.";
    return;
  }
  readingMedia.value = true;
  error.value = "";
  try {
    const added = await Promise.all(
      files.map(
        (file) =>
          new Promise<DecisionMedia>((resolve, reject) => {
            const reader = new FileReader();
            reader.onerror = () =>
              reject(new Error(`Could not read ${file.name}`));
            reader.onload = () =>
              resolve({
                id: crypto.randomUUID(),
                name: file.name,
                type: file.type.startsWith("image/") ? "image" : "video",
                data: String(reader.result),
              });
            reader.readAsDataURL(file);
          }),
      ),
    );
    media.value.push(...added);
  } catch (e) {
    error.value = e instanceof Error ? e.message : "Could not read attachment.";
  } finally {
    readingMedia.value = false;
  }
}
onBeforeUnmount(() => {
  controller?.abort();
  clearTimeout(copyTimer);
});
</script>
