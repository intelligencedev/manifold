import { createApp } from "vue";
import { createPinia } from "pinia";
import { VueQueryPlugin, QueryClient } from "@tanstack/vue-query";
import { observeWindow } from "@/lib/windowHealth";
import { installDisableInputCorrections } from "@/lib/disableInputCorrections";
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
import { connectSpeech } from "@/composables/speechFocus";
import { useChatStore } from "@/stores/chat";
import { useProjectsStore } from "@/stores/projects";

const app = createApp(App);
app.onUnmount(installDisableInputCorrections());
if (isDesktop()) app.onUnmount(observeWindow());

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
const chat = useChatStore();
const projects = useProjectsStore();
app.onUnmount(
  connectSpeech(
    tts,
    () => chat.activeSessionId,
    () => projects.currentProjectId,
  ),
);

app.mount("#app");
if (isDesktop()) void reportLaunch(router.isReady());
