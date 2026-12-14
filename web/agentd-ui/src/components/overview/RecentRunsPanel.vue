<template>
  <section class="halo-surface flex flex-col gap-3">
    <h2 class="text-base font-semibold">Recent runs</h2>
    <p v-if="message || !runs.length" class="text-sm text-muted-foreground">
      {{ message || "No recent runs in this range." }}
    </p>
    <div v-else class="overflow-auto">
      <table class="w-full text-left text-xs tabular-nums">
        <caption class="sr-only">
          Latest runs in the selected time range
        </caption>
        <thead class="text-muted-foreground">
          <tr>
            <th>Started</th>
            <th class="w-2/5">Run ID</th>
            <th>State</th>
            <th class="whitespace-nowrap text-right">Tokens</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="run in runs" :key="run.id" class="border-t border-border">
            <td>
              <time :datetime="run.createdAt">{{
                new Date(run.createdAt).toLocaleString()
              }}</time>
            </td>
            <td class="font-mono">{{ run.id }}</td>
            <td class="whitespace-nowrap">{{ run.status }}</td>
            <td class="whitespace-nowrap text-right">
              {{ run.tokens?.toLocaleString() ?? "—" }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup lang="ts">
import type { AgentRun } from "@/api/client";
defineProps<{ runs: AgentRun[]; message: string }>();
</script>

<style scoped>
th,
td {
  padding: 0.6rem 0.25rem;
  vertical-align: top;
}
</style>
