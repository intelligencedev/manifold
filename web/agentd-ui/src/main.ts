import { createApp } from "vue";
import { createPinia } from "pinia";
import { VueQueryPlugin, QueryClient } from "@tanstack/vue-query";
import { reportLaunch } from "@/composables/launch";
import { isDesktop } from "@/lib/native";
import App from "./App.vue";
import router from "./router";
import "@fontsource/inter/latin-400.css";
import "@fontsource/inter/latin-500.css";
import "@fontsource/inter/latin-600.css";
import "@fontsource/ibm-plex-mono/latin-400.css";
import "@fontsource/ibm-plex-mono/latin-500.css";
import "@fontsource/ibm-plex-mono/latin-600.css";
import "@fontsource/instrument-serif/latin-400.css";
import "@fontsource/instrument-serif/latin-400-italic.css";
import "./assets/tailwind.css";
import "./assets/orbital.css";
import "./assets/vueflow.css";
import "@vue-flow/node-resizer/dist/style.css";
import "./assets/halo.css";
import { useThemeStore } from "@/stores/theme";
import { useTtsStore } from "@/stores/tts";
import {
  onAssistantDelta,
  onAssistantFinal,
  onAssistantRollback,
  onAssistantStop,
} from "@/lib/tts/supertonic/speechBus";

const app = createApp(App);

const pinia = createPinia();
app.use(pinia);
app.use(router);

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: 1,
      refetchOnWindowFocus: false,
    },
  },
});

app.use(VueQueryPlugin, {
  queryClient,
});

useThemeStore();

const tts = useTtsStore();
// tts.defaultEnabled is server config; pull it before the first conversation
// opens so a new chat speaks (or stays quiet) the way the operator set it.
void tts.loadServerSettings();
onAssistantDelta((sessionId, assistantId, delta) => {
  tts.pushAssistantDelta(sessionId, assistantId, delta);
});
onAssistantFinal((sessionId, assistantId, fullText) => {
  tts.finalizeAssistantSpeech(sessionId, assistantId, fullText);
});
onAssistantRollback((sessionId, assistantId, chars) => {
  tts.rollbackAssistantSpeech(sessionId, assistantId, chars);
});
onAssistantStop((sessionId) => {
  tts.stopSession(sessionId);
});

app.mount("#app");
if (isDesktop()) void reportLaunch(router.isReady());
