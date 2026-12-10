<template>
  <section
    class="max-h-[50%] shrink-0 space-y-2 overflow-y-auto rounded border border-border p-3 text-xs"
  >
    <header class="flex items-center justify-between">
      <h3 class="font-semibold">Project memory</h3>
      <button class="text-accent" @click="refetch()">Refresh</button>
    </header>
    <p v-if="isPending">Loading project memory…</p>
    <p v-if="error" role="alert">Could not load project memory.</p>
    <template v-if="data">
      <p class="text-subtle-foreground">
        {{ data.Project || "No project selected" }}
      </p>
      <details open>
        <summary class="cursor-pointer font-medium">Versions</summary>
        <p v-if="!data.Versions?.length" class="py-2">
          No project versions recorded.
        </p>
        <article
          v-for="v in data.Versions"
          :key="v.ID"
          class="space-y-1 border-t border-border py-2"
        >
          <p>
            <strong>{{ v.Property }}</strong> · {{ v.Value }}
          </p>
          <p>
            {{ v.Current ? "Current" : "Version" }} · effective
            {{ date(v.Effective) }} ·
            {{
              v.Feedback === "dispute"
                ? "Disputed"
                : v.Feedback === "confirm"
                  ? "Confirmed"
                  : "User reported"
            }}
          </p>
          <details>
            <summary class="cursor-pointer">Source and history</summary>
            <p>{{ v.Origin }} · session {{ v.Session }} · source {{ v.ID }}</p>
            <p v-if="v.Supersedes">Supersedes {{ v.Supersedes }}</p>
          </details>
          <div class="flex gap-3">
            <button
              v-if="v.Current"
              :disabled="busy"
              @click="start(v, 'correct')"
            >
              Correct
            </button>
            <button
              v-if="v.Current && v.Feedback !== 'dispute'"
              :disabled="busy"
              @click="start(v, 'dispute')"
            >
              Dispute
            </button>
            <button
              :disabled="busy"
              class="text-danger"
              @click="start(v, 'forget')"
            >
              Forget
            </button>
          </div>
          <form
            v-if="editing === v.ID"
            class="space-y-2"
            @submit.prevent="save(v)"
          >
            <label v-if="action === 'correct'" class="block"
              >New value
              <input
                v-model="value"
                maxlength="200"
                required
                class="w-full rounded border border-border bg-surface p-1"
              />
            </label>
            <p v-else-if="action === 'forget'">
              Forget this version and its feedback for this project? Earlier
              versions remain available. The source chat is retained.
            </p>
            <p v-else>
              Mark this version disputed and withhold its value from future
              project-memory answers?
            </p>
            <button :disabled="busy" class="mr-3 font-semibold">
              {{
                action === "forget"
                  ? "Forget version"
                  : action === "dispute"
                    ? "Mark disputed"
                    : "Save correction"
              }}
            </button>
            <button type="button" :disabled="busy" @click="editing = ''">
              Cancel
            </button>
          </form>
        </article>
      </details>
      <details open>
        <summary class="cursor-pointer font-medium">
          Evidence in final specialist requests
        </summary>
        <p v-if="!data.Answers?.length" class="py-2">
          No recorded requests for this session yet.
        </p>
        <details
          v-for="a in data.Answers"
          :key="a.ID"
          class="border-t border-border py-2"
        >
          <summary class="cursor-pointer">{{ a.Preview || a.ID }}</summary>
          <p class="text-subtle-foreground">
            Answer {{ a.ID }} · {{ a.Project || "No project" }}
          </p>
          <p v-if="!a.Versions?.length">
            No project version reached this request.
          </p>
          <p v-for="u in a.Versions" :key="u.Version">
            {{ u.Excerpt || "Removed version" }} · {{ u.Version }} ·
            {{ u.Reason }}
          </p>
        </details>
      </details>
      <details>
        <summary class="cursor-pointer font-medium">
          Shadow feedback judgments
        </summary>
        <p v-if="!data.ShadowFeedback?.length" class="py-2">
          No feedback judgments recorded for this session and project.
        </p>
        <article
          v-for="j in data.ShadowFeedback"
          :key="j.Message"
          class="space-y-1 border-t border-border py-2"
        >
          <p>
            <strong>{{ j.Relation }}</strong> ·
            {{ j.Model || j.ConfiguredModel }} · {{ j.QuestionVersion }}
          </p>
          <p>Earlier reply: {{ j.Prior }}</p>
          <p>Follow-up: {{ j.Followup }}</p>
          <p v-if="!j.Target">No version assigned.</p>
          <p v-for="c in j.Candidates" :key="c.Version">
            {{ c.Version === j.Target ? "Proposed target" : "Candidate" }} ·
            {{ c.Excerpt }} · {{ c.Version }}
          </p>
          <p class="text-subtle-foreground">
            Review only · {{ j.Usage.InputTokens }} input /
            {{ j.Usage.OutputTokens }} output tokens · {{ j.DecisionMs }} ms
            evaluation · {{ j.QueueMs }} ms waiting
          </p>
        </article>
      </details>
    </template>
    <p v-if="status" role="status">{{ status }}</p>
  </section>
</template>
<script setup lang="ts">
import { ref } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { apiClient } from "@/api/client";
import { isAxiosError } from "axios";
type Version = {
  ID: string;
  Property: string;
  Value: string;
  Session: string;
  Origin: string;
  Supersedes: string;
  Feedback: string;
  Effective: string;
  Current: boolean;
};
type View = {
  ShadowFeedback?: {
    Message: string;
    Relation: string;
    Model: string;
    ConfiguredModel: string;
    QuestionVersion: string;
    Target: string;
    Followup: string;
    Prior: string;
    Candidates: { Version: string; Excerpt: string }[];
    Usage: { InputTokens: number; OutputTokens: number };
    DecisionMs: number;
    QueueMs: number;
  }[];
  Project: string;
  Versions: Version[] | null;
  Answers:
    | {
        ID: string;
        Project: string;
        Preview: string;
        Versions:
          | {
              Version: string;
              Property: string;
              Excerpt: string;
              Reason: string;
            }[]
          | null;
      }[]
    | null;
};
const props = defineProps<{ session: string }>();
const url = "/debug/memory/project";
const options = { params: { session_id: props.session } };
const { data, isPending, error, refetch } = useQuery({
  queryKey: ["project-memory", props.session],
  queryFn: async () => (await apiClient.get<View>(url, options)).data,
});
const editing = ref(""),
  action = ref(""),
  value = ref(""),
  status = ref(""),
  busy = ref(false),
  project = ref("");
const date = (s: string) => new Date(s).toLocaleString();
function start(v: Version, kind: string) {
  editing.value = v.ID;
  action.value = kind;
  value.value = kind === "correct" ? v.Value : "";
  project.value = data.value?.Project ?? "";
  status.value = "";
}
async function save(v: Version) {
  if (busy.value) return;
  busy.value = true;
  try {
    await apiClient.post(
      url,
      {
        project: project.value,
        version: v.ID,
        action: action.value,
        value: value.value,
      },
      options,
    );
    editing.value = "";
    status.value = "Project memory updated.";
  } catch (e) {
    status.value =
      isAxiosError(e) && typeof e.response?.data === "string"
        ? e.response.data
        : "Could not update project memory.";
  } finally {
    await refetch();
    busy.value = false;
  }
}
</script>
