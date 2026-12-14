<template>
  <div v-if="isSetupRoute" class="min-h-screen bg-background text-foreground">
    <RouterView />
  </div>
  <AppShell
    v-else
    :host="appHost"
    :inspector="false"
    :sidebar-collapsed="effectiveSidebarCollapsed"
    :flush-main-top="route.name === 'chat'"
  >
    <template #rail>
      <AppSidebar
        :collapsed="effectiveSidebarCollapsed"
        @toggle="toggleSidebar"
      />
    </template>

    <template #topbar>
      <AppToolbar
        :title="sectionTitle"
        :scope="sectionCrumb"
        @toggle-sidebar="toggleSidebar"
      >
        <template #actions>
          <DesktopServerPort v-if="appHost === 'desktop'" />
          <Scratchpad />
          <button
            v-if="appHost === 'desktop'"
            type="button"
            class="rounded-md px-2 py-1 text-xs text-subtle-foreground hover:bg-muted hover:text-foreground"
            title="Stop scheduled work and quit Manifold"
            @click="quitManifold"
          >
            Quit Manifold
          </button>
          <AccountButton
            v-if="appHost !== 'desktop'"
            :username="user?.name || user?.email"
          />
        </template>
      </AppToolbar>
    </template>

    <RouterView />
    <MCommandBar v-if="commandOpen" @close="closeCommand" />
  </AppShell>
  <MDialogHost />
</template>

<script setup lang="ts">
import { fetchCurrentUser, type CurrentUser } from "@/api/account";
import { countWindowError } from "@/lib/windowHealth";
import { computed, onBeforeUnmount, onErrorCaptured, onMounted, ref } from "vue";
import { RouterView, useRoute, useRouter } from "vue-router";
import AccountButton from "@/components/AccountButton.vue";
import DesktopServerPort from "@/components/DesktopServerPort.vue";
import Scratchpad from "@/components/Scratchpad.vue";
import AppShell from "@/components/ui/AppShell.vue";
import AppSidebar from "@/components/ui/AppSidebar.vue";
import AppToolbar from "@/components/ui/AppToolbar.vue";
import MCommandBar from "@/components/ui/MCommandBar.vue";
import MDialogHost from "@/components/ui/MDialogHost.vue";
import { connectDesktopCommands } from "@/lib/desktopCommands";
import { connectDesktopExternalLinks } from "@/lib/desktopExternalLinks";
import { connectDesktopProjectCatalog } from "@/lib/desktopProjectCatalog";
import { connectDesktopDeepLinks } from "@/lib/desktopDeepLinks";
import { isDesktop, quitManifold } from "@/lib/native";
import { useProjectsStore } from "@/stores/projects";

onErrorCaptured(countWindowError);

const route = useRoute();
const router = useRouter();
const projectsStore = useProjectsStore();
const isSetupRoute = computed(() => route.name === "setup");
const appHost = isDesktop() ? "desktop" : "web";

const user = ref<CurrentUser | null>(null);
const commandOpen = ref(false);
const sidebarCollapsed = ref(
  typeof window !== "undefined" &&
    window.localStorage.getItem("agentd.ui.sidebar-collapsed") === "true",
);
const compactViewport = ref(false);
const compactSidebarOpen = ref(false);
let compactMediaQuery: MediaQueryList | undefined;
let disconnectDesktopCommands: (() => void) | undefined;
let disconnectDesktopExternalLinks: (() => void) | undefined;
let disconnectDesktopProjectCatalog: (() => void) | undefined;
let disconnectDesktopDeepLinks: (() => void) | undefined;

const effectiveSidebarCollapsed = computed(() =>
  compactViewport.value ? !compactSidebarOpen.value : sidebarCollapsed.value,
);

const metaSource = computed(() => {
  const matched = [...route.matched]
    .reverse()
    .find((record) => record.meta?.title || record.meta?.purpose);
  return matched?.meta ?? route.meta;
});

const sectionTitle = computed(() =>
  String(metaSource.value.title ?? metaSource.value.label ?? "Manifold"),
);

const sectionCrumb = computed(() => {
  const purpose = metaSource.value.purpose;
  return purpose ? String(purpose) : undefined;
});

function openCommand() {
  commandOpen.value = true;
}

function closeCommand() {
  commandOpen.value = false;
}

function toggleSidebar() {
  if (compactViewport.value) {
    compactSidebarOpen.value = !compactSidebarOpen.value;
    return;
  }
  sidebarCollapsed.value = !sidebarCollapsed.value;
  window.localStorage.setItem(
    "agentd.ui.sidebar-collapsed",
    String(sidebarCollapsed.value),
  );
}

function handleViewportChange(event: MediaQueryListEvent | MediaQueryList) {
  compactViewport.value = event.matches;
  compactSidebarOpen.value = false;
}

function handleGlobalKeydown(event: KeyboardEvent) {
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
    event.preventDefault();
    openCommand();
  }
}

onMounted(async () => {
  window.addEventListener("keydown", handleGlobalKeydown);

  disconnectDesktopCommands = connectDesktopCommands({
    navigate: (path) => void router.push(path),
    toggleSidebar,
    openCommandPalette: openCommand,
  });
  disconnectDesktopExternalLinks = connectDesktopExternalLinks();
  disconnectDesktopProjectCatalog = connectDesktopProjectCatalog({
    register: projectsStore.registerProject,
    setCurrent: projectsStore.setCurrent,
  });
  disconnectDesktopDeepLinks = await connectDesktopDeepLinks(
    (path) => void router.push(path),
  );

  compactMediaQuery = window.matchMedia("(max-width: 1100px)");
  handleViewportChange(compactMediaQuery);
  compactMediaQuery.addEventListener("change", handleViewportChange);
  user.value = await fetchCurrentUser();
});

onBeforeUnmount(() => {
  window.removeEventListener("keydown", handleGlobalKeydown);
  disconnectDesktopCommands?.();
  disconnectDesktopExternalLinks?.();
  disconnectDesktopProjectCatalog?.();
  disconnectDesktopDeepLinks?.();
  compactMediaQuery?.removeEventListener("change", handleViewportChange);
});
</script>
