<script setup lang="ts">
import { computed } from "vue";
import type { ExperimentSpec, Run, RunResult } from "@/api/playground";
import { compare, headline, answerTime } from "@/lib/workshop/compare";
const props = defineProps<{
  spec: ExperimentSpec;
  run: Run | null;
  results: RunResult[];
}>();
const data = computed(() =>
  compare(props.spec, props.run ?? undefined, props.results),
);
</script>
<template>
  <div class="min-h-0 overflow-auto text-sm">
    <p class="mb-3 font-semibold">{{ headline(data, run ?? undefined) }}</p>
    <table class="w-full text-left">
      <thead class="sticky top-0 bg-surface">
        <tr>
          <th>Example</th>
          <th
            v-for="col in data.columns"
            :key="col.id"
            class="min-w-64 p-2 align-top"
          >
            {{ col.letter }} · {{ col.model }} · {{ col.promptVersionId }}
            <p v-if="col.scored">
              {{ col.good }} / {{ col.scored }} passed · mean
              {{ col.mean.toFixed(2) }}
            </p>
            <details v-if="col.template">
              <summary class="cursor-pointer">Prompt</summary>
              <pre
                class="max-h-48 overflow-auto whitespace-pre-wrap font-normal"
                >{{ col.template }}</pre
              >
            </details>
          </th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="line in data.lines"
          :key="line.row.id"
          class="border-t border-border align-top"
        >
          <th class="min-w-32 p-2 break-words text-xs">
            {{ line.row.id }}
            <pre class="whitespace-pre-wrap font-normal">{{
              line.row.inputs
            }}</pre>
          </th>
          <td v-for="(cell, i) in line.cells" :key="i" class="p-2">
            <template v-if="cell"
              ><p
                class="text-xs"
                :class="cell.failed ? 'text-danger' : 'text-muted-foreground'"
              >
                {{ cell.score?.toFixed(2) }} {{ cell.words }}
                {{ answerTime(cell.result.latency) }}
              </p>
              <p class="whitespace-pre-wrap break-words">
                {{ cell.result.output }}
              </p></template
            >
            <span v-else>Pending</span>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
