<template>
  <span
    v-if="address"
    class="font-mono text-[10px] uppercase tracking-[0.08em] text-faint-foreground"
    :aria-label="`Server address ${address}`"
    :title="`Manifold API address: ${address}`"
  >
    {{ address }}
  </span>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from "vue";

import { getDesktopRuntimeInfo } from "@/api/desktop";

const host = ref("");
const port = ref("");
const address = computed(() => {
  if (!host.value || !port.value) return "";
  const formattedHost = host.value.includes(":") ? `[${host.value}]` : host.value;
  return `${formattedHost}:${port.value}`;
});

onMounted(async () => {
  try {
    const runtime = await getDesktopRuntimeInfo();
    host.value = runtime.host;
    port.value = runtime.port;
  } catch {
    // Keep the header uncluttered if the desktop runtime endpoint is unavailable.
  }
});
</script>
