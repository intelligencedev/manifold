<template>
  <!-- Command rules are a list of records, which the generic recursive editor
       rendered as an unreadable stack of index-labelled boxes. One row per rule
       across the full width is the shape operators actually reason about. -->
  <section class="rounded-md border border-border/60 bg-surface-muted/30">
    <header
      class="flex flex-wrap items-start justify-between gap-4 border-b border-border/50 px-4 py-3"
    >
      <div class="min-w-0 max-w-3xl">
        <h3 class="text-sm font-semibold text-foreground">Execution policy</h3>
        <p class="mt-1 text-xs leading-relaxed text-subtle-foreground">
          Rules are matched in order against the command an agent wants to run.
          The first match decides: <strong>allow</strong> runs it,
          <strong>ask</strong> asks you first, <strong>deny</strong> blocks it.
          Anything unmatched is denied.
        </p>
      </div>
      <button
        type="button"
        class="shrink-0 rounded bg-accent px-3 py-2 text-xs font-semibold text-accent-foreground hover:bg-accent/90 disabled:opacity-60"
        :disabled="saving"
        @click="save"
      >
        Save execution policy
      </button>
    </header>

    <div class="space-y-5 p-4">
      <div class="space-y-2">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <p class="field-group-caption">Command rules · {{ rules.length }}</p>
          <button
            type="button"
            class="rounded border border-border/70 px-2 py-1 text-xs text-subtle-foreground hover:text-foreground"
            @click="addRule"
          >
            Add rule
          </button>
        </div>

        <p v-if="!rules.length" class="text-xs text-faint-foreground">
          No rules configured, so every command is denied.
        </p>

        <div v-else class="overflow-x-auto">
          <table class="w-full min-w-[46rem] border-collapse text-sm">
            <thead>
              <tr class="border-b border-border/50 text-left">
                <th class="w-[22%] px-2 py-1.5">
                  <span class="field-label">Pattern</span>
                </th>
                <th class="w-[13%] px-2 py-1.5">
                  <span class="field-label">Decision</span>
                </th>
                <th class="w-[18%] px-2 py-1.5">
                  <span class="field-label">ID</span>
                </th>
                <th class="w-[17%] px-2 py-1.5">
                  <span class="field-label">Contexts</span>
                </th>
                <th class="px-2 py-1.5">
                  <span class="field-label">Justification</span>
                </th>
                <th class="w-8 px-2 py-1.5">
                  <span class="sr-only">Remove</span>
                </th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="(rule, index) in rules"
                :key="index"
                class="border-b border-border/30 last:border-0"
              >
                <td class="px-2 py-1.5 align-top">
                  <input
                    :value="joinList(rule.pattern)"
                    type="text"
                    class="field-input font-mono text-xs"
                    placeholder="go, test"
                    :aria-label="`Rule ${index + 1} pattern`"
                    @input="
                      updateRule(index, {
                        pattern: splitList(
                          ($event.target as HTMLInputElement).value,
                        ),
                      })
                    "
                  />
                </td>
                <td class="px-2 py-1.5 align-top">
                  <select
                    :value="rule.decision || 'allow'"
                    class="field-input"
                    :aria-label="`Rule ${index + 1} decision`"
                    @change="
                      updateRule(index, {
                        decision: ($event.target as HTMLSelectElement).value,
                      })
                    "
                  >
                    <option
                      v-for="option in DECISIONS"
                      :key="option"
                      :value="option"
                    >
                      {{ option }}
                    </option>
                  </select>
                </td>
                <td class="px-2 py-1.5 align-top">
                  <input
                    :value="rule.id ?? ''"
                    type="text"
                    class="field-input font-mono text-xs"
                    placeholder="custom:rg"
                    :aria-label="`Rule ${index + 1} id`"
                    @input="
                      updateRule(index, {
                        id: ($event.target as HTMLInputElement).value,
                      })
                    "
                  />
                </td>
                <td class="px-2 py-1.5 align-top">
                  <input
                    :value="joinList(rule.contexts)"
                    type="text"
                    class="field-input font-mono text-xs"
                    placeholder="cli, terminal"
                    :aria-label="`Rule ${index + 1} contexts`"
                    @input="
                      updateRule(index, {
                        contexts: splitList(
                          ($event.target as HTMLInputElement).value,
                        ),
                      })
                    "
                  />
                </td>
                <td class="px-2 py-1.5 align-top">
                  <input
                    :value="rule.justification ?? ''"
                    type="text"
                    class="field-input"
                    placeholder="why this rule exists"
                    :aria-label="`Rule ${index + 1} justification`"
                    @input="
                      updateRule(index, {
                        justification: ($event.target as HTMLInputElement)
                          .value,
                      })
                    "
                  />
                </td>
                <td class="px-2 py-1.5 align-top">
                  <button
                    type="button"
                    class="rounded px-1.5 py-1 text-xs text-subtle-foreground hover:text-destructive"
                    :aria-label="`Remove rule ${index + 1}`"
                    @click="removeRule(index)"
                  >
                    ✕
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div class="space-y-1 border-t border-border/40 pt-4">
        <label for="exec-block-binaries" class="field-label">
          Blocked binaries · one per line
        </label>
        <textarea
          id="exec-block-binaries"
          :value="blockBinariesText"
          rows="3"
          class="field-input resize-y font-mono text-xs sm:max-w-md"
          placeholder="curl&#10;wget"
          @input="
            blockBinariesText = ($event.target as HTMLTextAreaElement).value
          "
        ></textarea>
        <p class="text-[11px] text-faint-foreground">
          Blocked outright, whatever the rules above decide.
        </p>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { ref, watch } from "vue";

type CommandRule = {
  id?: string;
  decision?: string;
  pattern?: string[];
  contexts?: string[];
  justification?: string;
};

const DECISIONS = ["allow", "ask", "deny"];

const props = defineProps<{
  /** The `exec` group from serverConfig. */
  config: Record<string, unknown>;
  saving?: boolean;
}>();

const emit = defineEmits<{ save: [group: string, value: unknown] }>();

const rules = ref<CommandRule[]>([]);
const blockBinariesText = ref("");

watch(
  () => props.config,
  (config) => {
    const source = Array.isArray(config?.commandRules)
      ? (config.commandRules as CommandRule[])
      : [];
    rules.value = JSON.parse(JSON.stringify(source));
    const binaries = Array.isArray(config?.blockBinaries)
      ? (config.blockBinaries as unknown[])
      : [];
    blockBinariesText.value = binaries.map((item) => String(item)).join("\n");
  },
  { immediate: true, deep: true },
);

function updateRule(index: number, patch: Partial<CommandRule>) {
  rules.value = rules.value.map((rule, position) =>
    position === index ? { ...rule, ...patch } : rule,
  );
}

function addRule() {
  rules.value = [
    ...rules.value,
    { id: "", decision: "allow", pattern: [], contexts: [], justification: "" },
  ];
}

function removeRule(index: number) {
  rules.value = rules.value.filter((_, position) => position !== index);
}

function splitList(value: string): string[] {
  return value
    .split(",")
    .map((entry) => entry.trim())
    .filter(Boolean);
}

function joinList(value: string[] | undefined): string {
  return Array.isArray(value) ? value.join(", ") : "";
}

function save() {
  // Only the two keys this form owns are emitted; the server merges them into
  // the stored exec group so sandbox and terminal settings survive.
  emit("save", "exec", {
    commandRules: rules.value.map((rule) => ({
      ...rule,
      pattern: rule.pattern ?? [],
      contexts: rule.contexts ?? [],
    })),
    blockBinaries: splitLines(blockBinariesText.value),
  });
}

function splitLines(value: string): string[] {
  return value
    .split("\n")
    .map((entry) => entry.trim())
    .filter(Boolean);
}
</script>
