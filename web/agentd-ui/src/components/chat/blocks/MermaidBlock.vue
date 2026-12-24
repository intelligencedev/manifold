<template>
  <BlockFrame
    label="Mermaid diagram"
    :source="source"
    filename="diagram.mmd"
    mime-type="text/plain;charset=utf-8"
    :mode="canPreview ? mode : 'source'"
    :can-preview="canPreview"
    :notice="notice"
    @update:mode="mode = $event"
  >
    <template #preview>
      <img
        v-if="imageUrl"
        :src="imageUrl"
        :alt="title"
        :width="width || undefined"
        :height="height || undefined"
        class="mx-auto block h-auto max-w-none"
      />
    </template>
  </BlockFrame>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import BlockFrame from "./BlockFrame.vue";
import { drawMermaid, extractMermaidTitle } from "@/lib/render/mermaid";
import { useThemeStore } from "@/stores/theme";

const props = defineProps<{
  source: string;
  closed: boolean;
}>();

const themeStore = useThemeStore();
const mode = ref<"preview" | "source">("preview");
const imageUrl = ref("");
const width = ref(0);
const height = ref(0);
const errorText = ref("");
const title = computed(() => extractMermaidTitle(props.source));
const canPreview = computed(() => props.closed && Boolean(imageUrl.value) && !errorText.value);
const notice = computed(() => {
  if (!props.closed) return "Streaming…";
  return errorText.value;
});

let drawSeq = 0;

function releaseUrl() {
  if (imageUrl.value) {
    URL.revokeObjectURL(imageUrl.value);
    imageUrl.value = "";
  }
}

async function renderDiagram() {
  const seq = ++drawSeq;
  errorText.value = "";
  if (!props.closed || !props.source.trim()) {
    releaseUrl();
    return;
  }
  try {
    const result = await drawMermaid(props.source);
    if (seq !== drawSeq) return;
    releaseUrl();
    const blob = new Blob([result.svg], { type: "image/svg+xml" });
    imageUrl.value = URL.createObjectURL(blob);
    width.value = result.width;
    height.value = result.height;
  } catch (err) {
    if (seq !== drawSeq) return;
    releaseUrl();
    errorText.value =
      err instanceof Error && err.message
        ? err.message
        : "This diagram could not be drawn.";
  }
}

watch(
  [() => props.source, () => props.closed, () => themeStore.resolvedThemeId],
  renderDiagram,
  { immediate: true },
);

onBeforeUnmount(() => {
  drawSeq++;
  releaseUrl();
});
</script>
