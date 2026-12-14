<template>
  <div class="halo-surface flex h-full flex-col overflow-hidden p-5">
    <header class="flex items-center justify-between gap-2">
      <h2 class="text-base font-semibold">Specialist configuration</h2>
      <MBadge v-if="!message" tone="neutral"
        >{{ agents.length.toLocaleString() }} total</MBadge
      >
    </header>
    <p
      v-if="message || !agents.length"
      class="mt-4 text-sm text-muted-foreground"
    >
      {{ message || "No specialists configured." }}
    </p>

    <div v-else class="mt-4 overflow-auto rounded-lg border border-border">
      <MRow v-for="agent in agents" :key="agent.name">
        <template #avatar>
          {{ initials(agent.name) }}
        </template>
        <template #title>
          <p class="truncate">
            {{ agent.name }}
          </p>
        </template>
        <template #meta>
          <p class="truncate">
            {{ agent.model || "Model not set" }}
          </p>
        </template>
        <template #status>
          <MBadge :tone="agent.credentialsUnavailable ? 'warn' : 'neutral'">
            {{
              agent.credentialsUnavailable
                ? "Missing credentials"
                : agent.paused
                  ? "Paused"
                  : "Enabled"
            }}
          </MBadge>
        </template>
      </MRow>
    </div>
  </div>
</template>

<script setup lang="ts">
import type { Specialist } from "@/api/client";
import MBadge from "@/components/ui/MBadge.vue";
import MRow from "@/components/ui/MRow.vue";

defineProps<{ agents: Specialist[]; message: string }>();

const initials = (value: string) => {
  return value
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((part) => part[0]?.toUpperCase())
    .join("");
};
</script>
