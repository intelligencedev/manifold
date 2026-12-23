<template>
  <BlockFrame
    label="SVG drawing"
    :source="source"
    filename="drawing.svg"
    mime-type="image/svg+xml;charset=utf-8"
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
import { prepareSvg } from "@/lib/render/svg";

const props = defineProps<{
  source: string;
  closed: boolean;
}>();

const mode = ref<"preview" | "source">("preview");
const imageUrl = ref("");
const width = ref(0);
const height = ref(0);
const title = ref("Diagram");
const errorText = ref("");
const canPreview = computed(() => props.closed && Boolean(imageUrl.value) && !errorText.value);
const notice = computed(() => {
  if (!props.closed) return "Streaming…";
  return errorText.value;
});

function releaseUrl() {
  if (imageUrl.value) {
    URL.revokeObjectURL(imageUrl.value);
    imageUrl.value = "";
  }
}

function buildSvg() {
  errorText.value = "";
  if (!props.closed || !props.source.trim()) {
    releaseUrl();
    return;
  }
  try {
    const prepared = prepareSvg(props.source);
    releaseUrl();
    const blob = new Blob([prepared.svg], { type: "image/svg+xml" });
    imageUrl.value = URL.createObjectURL(blob);
    width.value = prepared.width;
    height.value = prepared.height;
    title.value = prepared.title;
  } catch (err) {
    releaseUrl();
    errorText.value =
      err instanceof Error && err.message
        ? err.message
        : "This drawing could not be shown.";
  }
}

watch([() => props.source, () => props.closed], buildSvg, { immediate: true });
onBeforeUnmount(releaseUrl);
</script>
