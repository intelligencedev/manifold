<script setup lang="ts">
import ChatBrowser from "./ChatBrowser.vue";
import ChatSafari from "./ChatSafari.vue";

const props = defineProps<{
  chat: string;
  project: string;
  saving: boolean;
  chromeOnly: boolean;
}>();
function scope(route: string) {
  return JSON.stringify([route, props.chat, props.project]);
}
const emit = defineEmits<{ "update:chromeOnly": [enabled: boolean] }>();
</script>

<template>
  <!-- A pending change disposes dialogs, previews and in-flight requests.
       Mount fresh controls for the committed project, even after a rollback. -->
  <template v-if="!saving">
    <ChatBrowser
      :key="scope('chrome')"
      chrome
      :chat="chat"
      :chrome-only="chromeOnly"
      @update:chrome-only="emit('update:chromeOnly', $event)"
    />
    <ChatSafari :key="scope('safari')" :chat="chat" />
    <ChatBrowser :key="scope('managed')" :chat="chat" />
  </template>
</template>
