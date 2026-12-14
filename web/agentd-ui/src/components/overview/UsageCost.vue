<script setup lang="ts">
import { useRouter } from "vue-router";
import type { Snapshot } from "@/api/diagnostics";
defineProps<{ snapshot: Snapshot }>();
const router = useRouter();
const format = new Intl.NumberFormat(undefined, {
  maximumSignificantDigits: 5,
});
</script>
<template>
  <div class="mt-3 space-y-1 text-xs">
    <p>
      {{ snapshot.estimated.attempts }} estimated ·
      {{ snapshot.missingUsage }} unreported
    </p>
    <ul
      v-if="snapshot.estimates?.length"
      aria-label="Estimated cost by currency"
    >
      <li v-for="cost in snapshot.estimates" :key="cost.currency">
        Estimated {{ cost.currency }} {{ format.format(cost.amount) }} ·
        {{ cost.priced }} of
        {{
          snapshot.measured.attempts +
          snapshot.estimated.attempts +
          snapshot.missingUsage
        }}
        requests priced
      </li>
    </ul>
    <p v-else>Pricing unavailable</p>
    <button
      type="button"
      @click="
        router.push({ name: 'settings', query: { section: 'diagnostics' } })
      "
      class="halo-focus inline-block text-accent"
    >
      {{
        snapshot.estimates?.length
          ? "Rates from Settings"
          : "Configure API rates"
      }}
      →
    </button>
  </div>
</template>
