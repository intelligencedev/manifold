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

    <div class="min-h-0 flex-1 overflow-auto p-2">
      <section v-for="group in groups" :key="group.label" class="mb-3">
        <p
          v-if="!collapsed"
          class="mb-1 px-2 pt-1 font-mono text-[9px] font-medium uppercase tracking-[0.13em] text-faint-foreground"
        >
          {{ group.label }}
        </p>
        <div class="space-y-0.5">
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
              <span v-else class="font-mono text-[8px] font-semibold">{{
                item.glyph
              }}</span>
            </template>
            {{ item.label }}
          </SidebarItem>
        </div>
      </section>
    </div>

    <div
      id="chat-session-panel-host"
      v-show="isChatRoute && !collapsed"
      class="sidebar-conversations min-h-0 flex-[0_1_42%] overflow-hidden border-t border-border"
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
import { computed, type Component } from "vue";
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
import SpecialistsButton from "@/components/icons/SpecialistsButton.vue";
import MIconButton from "./MIconButton.vue";
import SidebarItem from "./SidebarItem.vue";

defineEmits<{ toggle: [] }>();
defineProps<{ collapsed: boolean }>();

type NavItem = { name: string; label: string; glyph: string; icon?: Component };
const route = useRoute();
const router = useRouter();
const isChatRoute = computed(() => route.name === "chat");

// Grouping and icons belong to the sidebar. Navigation names, labels
// and keyboard-search entries come from the same route metadata.
const sections = [
  { label: "Work", names: ["chat", "realtime", "projects"] },
  {
    label: "Build",
    names: ["specialists", "playground", "mass", "decisions", "flow"],
  },
  {
    label: "Operate",
    names: ["overview", "pulse", "durable", "codeqa", "beliefs"],
  },
];
const icons: Partial<Record<string, Component>> = {
  chat: ChatButton,
  realtime: Realtime,
  projects: ProjectsButton,
  specialists: SpecialistsButton,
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
            glyph: String(meta.glyph),
            icon: icons[name],
          });
      }
      return { label, items };
    })
    .filter((group) => group.items.length > 0);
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
