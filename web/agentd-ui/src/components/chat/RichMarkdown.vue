<template>
  <div v-if="source" class="chat-markdown rich-markdown">
    <template v-for="block in blocks" :key="block.key">
      <div
        v-if="block.type === 'markdown'"
        class="response-markdown-block"
        v-html="block.html"
      ></div>
      <MermaidBlock
        v-else-if="block.type === 'mermaid'"
        :source="block.source"
        :closed="block.closed"
      />
      <SvgBlock
        v-else-if="block.type === 'svg'"
        :source="block.source"
        :closed="block.closed"
      />
      <HtmlBlock
        v-else-if="block.type === 'html'"
        :source="block.source"
        :closed="block.closed"
        :preview="block.preview"
        :interactive="block.interactive"
      />
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from "vue";
import { renderBlocks } from "@/utils/markdown";
import MermaidBlock from "./blocks/MermaidBlock.vue";
import SvgBlock from "./blocks/SvgBlock.vue";
import HtmlBlock from "./blocks/HtmlBlock.vue";

const props = withDefaults(
  defineProps<{
    source: string;
    streaming?: boolean;
    projectId?: string;
    projectRoot?: string;
  }>(),
  {
    streaming: false,
    projectId: undefined,
    projectRoot: undefined,
  },
);

const blocks = computed(() =>
  renderBlocks(props.source, {
    streaming: props.streaming,
    projectId: props.projectId,
    projectRoot: props.projectRoot,
  }),
);
</script>
