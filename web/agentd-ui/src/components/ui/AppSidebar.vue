<template>
  <nav
    :class="[
      'flex h-full min-h-0 flex-col border-r border-border bg-muted',
      collapsed
        ? 'w-[var(--app-sidebar-collapsed-width)]'
        : 'w-[var(--app-sidebar-width)]',
    ]"
    aria-label="Primary navigation"
  >
    <div
      class="flex h-[var(--app-toolbar-height)] shrink-0 items-center border-b border-border"
      :class="collapsed ? 'justify-center' : 'gap-2 px-3'"
    >
      <img
        v-if="!collapsed"
        :src="logoUrl"
        alt=""
        class="h-5 w-5 shrink-0 rounded-sm object-contain"
        aria-hidden="true"
      />
      <span
        v-if="!collapsed"
        class="min-w-0 flex-1 truncate text-[13px] font-semibold"
        >Manifold</span
      >
      <MIconButton
        size="sm"
        :aria-label="collapsed ? 'Expand sidebar' : 'Collapse sidebar'"
        @click="$emit('toggle')"
      >
        <svg
          viewBox="0 0 24 24"
          class="h-4 w-4"
          fill="none"
          stroke="currentColor"
          stroke-width="1.5"
        >
          <path :d="collapsed ? 'm9 6 6 6-6 6' : 'm15 6-6 6 6 6'" />
        </svg>
      </MIconButton>
    </div>

    <div
      class="min-h-0 overflow-auto p-2"
      :class="isChatRoute && !collapsed ? 'max-h-[45%] shrink-0' : 'flex-1'"
    >
      <section v-for="group in navigation" :key="group.label" class="mb-1">
        <button
          v-if="
            !collapsed &&
            usesWorkspaceNavigation &&
            group.label !== 'Work' &&
            route.meta.workspace !== group.label
          "
          class="flex w-full items-center justify-between rounded px-2 py-1.5 text-xs font-medium text-subtle-foreground hover:bg-surface-muted focus-visible:shadow-outline"
          :aria-expanded="!!expanded[group.label]"
          @click="expanded[group.label] = !expanded[group.label]"
        >
          {{ group.label }}
          <span aria-hidden="true">{{
            expanded[group.label] ? "−" : "+"
          }}</span>
        </button>
        <p
          v-else-if="!collapsed && !isChatRoute"
          class="px-2 py-2 text-xs font-semibold text-subtle-foreground"
        >
          {{ group.label }}
        </p>
        <div
          v-show="
            collapsed ||
            !usesWorkspaceNavigation ||
            route.meta.workspace === group.label ||
            group.label === 'Work' ||
            expanded[group.label]
          "
          class="space-y-0.5"
        >
          <SidebarItem
            v-for="item in group.items"
            :key="item.name"
            :to="target(item.name)"
            :active="isActive(item.name)"
            :collapsed="collapsed"
            :aria-label="item.label"
            :title="collapsed ? item.label : undefined"
          >
            <template #icon>
              <component
                v-if="item.icon"
                :is="item.icon"
                class="h-4 w-4"
                aria-hidden="true"
              />
              <svg
                v-else
                class="h-4 w-4"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path :d="item.path" />
              </svg>
            </template>
            {{ item.label }}
          </SidebarItem>
        </div>
      </section>
    </div>

    <div
      id="chat-session-panel-host"
      v-show="isChatRoute && !collapsed"
      class="sidebar-conversations min-h-0 flex-1 overflow-hidden border-t border-border"
      aria-label="Chat conversations"
    ></div>

    <div class="shrink-0 border-t border-border p-2">
      <SidebarItem
        :to="{ name: 'settings' }"
        :active="isActive('settings')"
        :collapsed="collapsed"
        aria-label="Settings"
        :title="collapsed ? 'Settings' : undefined"
      >
        <template #icon
          ><SettingsButton class="h-4 w-4" aria-hidden="true"
        /></template>
        Settings
      </SidebarItem>
    </div>
  </nav>
</template>

<script setup lang="ts">
import { reactive, computed, type Component } from "vue";
import { useRoute, useRouter } from "vue-router";
import logoUrl from "@/assets/images/manifold_logo.png";
import ChatButton from "@/components/icons/ChatButton.vue";
import FlowButton from "@/components/icons/FlowButton.vue";
import OverviewButton from "@/components/icons/OverviewButton.vue";
import PlaygroundButton from "@/components/icons/PlaygroundButton.vue";
import ProjectsButton from "@/components/icons/ProjectsButton.vue";
import PulseButton from "@/components/icons/PulseButton.vue";
import Realtime from "@/components/icons/Realtime.vue";
import SettingsButton from "@/components/icons/SettingsButton.vue";
import AgentsButton from "@/components/icons/AgentsButton.vue";
import MIconButton from "./MIconButton.vue";
import SidebarItem from "./SidebarItem.vue";

defineEmits<{ toggle: [] }>();
defineProps<{ collapsed: boolean }>();

type NavItem = { name: string; label: string; path?: string; icon?: Component };
const expanded = reactive<Record<string, boolean>>({
  Build: true,
  Operate: true,
});
const route = useRoute();
const router = useRouter();
const isChatRoute = computed(() => route.name === "chat");
const usesWorkspaceNavigation = computed(
  () =>
    isChatRoute.value ||
    route.name === "settings" ||
    Boolean(route.meta.workspace),
);

// Grouping and icons belong to the sidebar. Navigation names, labels
// and keyboard-search entries come from the same route metadata.
const sections = [
  { label: "Work", names: ["chat", "realtime", "projects"] },
  {
    label: "Build",
    names: ["agents", "playground", "decisions", "flow"],
  },
  {
    label: "Operate",
    names: ["overview", "pulse", "durable", "beliefs"],
  },
];
const paths: Record<string, string> = {
  decisions: "M12 21v-7L5 7m7 7 7-7M3 11V5h6m6 0h6v6",
  durable: "M9 5h12M9 12h12M9 19h12M3 5l1 1 2-3M3 12l1 1 2-3M3 19l1 1 2-3",
  beliefs: "M12 6C9 3 5 3 2 4v15c3-1 7-1 10 1 3-2 7-2 10-1V4c-3-1-7-1-10 2v14",
};
const icons: Partial<Record<string, Component>> = {
  chat: ChatButton,
  realtime: Realtime,
  projects: ProjectsButton,
  agents: AgentsButton,
  playground: PlaygroundButton,
  flow: FlowButton,
  overview: OverviewButton,
  pulse: PulseButton,
};
const groups = computed(() => {
  const routes = new Map(
    router.getRoutes().map((record) => [record.name, record.meta]),
  );
  return sections
    .map(({ label, names }) => {
      const items: NavItem[] = [];
      for (const name of names) {
        const meta = routes.get(name);
        if (meta?.nav)
          items.push({
            name,
            label: String(meta.label),
            path: paths[name],
            icon: icons[name],
          });
      }
      return { label, items };
    })
    .filter((group) => group.items.length > 0);
});

const navigation = computed(() => {
  const active = groups.value.find(
    (group) => group.label === route.meta.workspace,
  );
  return active
    ? [active, ...groups.value.filter((group) => group !== active)]
    : groups.value;
});

function isActive(name: string) {
  if (name === "playground")
    return route.matched.some((record) => record.name === "playground");
  if (name === "durable") return String(route.name ?? "").startsWith("durable");
  return route.matched.some((record) => record.name === name);
}

function target(name: string) {
  if (name === "playground") return { name: "playground-prompts" };
  return { name };
}
</script>
