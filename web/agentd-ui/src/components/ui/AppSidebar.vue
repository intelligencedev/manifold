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
      class="flex h-[var(--app-toolbar-height)] shrink-0 items-center gap-2 border-b border-border px-3"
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
import StudioButton from "@/components/icons/StudioButton.vue";
import { betaGateEnabled, isNamedRouteGateOpen } from "@/router/gates";
import MIconButton from "./MIconButton.vue";
import SidebarItem from "./SidebarItem.vue";

defineEmits<{ toggle: [] }>();
defineProps<{ collapsed: boolean }>();

type NavItem = { name: string; label: string; glyph: string; icon?: Component };
const betaEnabled = betaGateEnabled();
const route = useRoute();
const router = useRouter();
const isChatRoute = computed(() => route.name === "chat");

// Every item is declared unconditionally; whether it is shown comes from the
// route's own `meta.gate`, so adding a gated surface means touching the router
// and nothing else.
const allGroups = computed<Array<{ label: string; items: NavItem[] }>>(() => [
  {
    label: "Work",
    items: [
      { name: "chat", label: "Chat", glyph: "CH", icon: ChatButton },
      { name: "realtime", label: "Realtime", glyph: "RT", icon: Realtime },
      {
        name: "projects",
        label: "Projects",
        glyph: "PR",
        icon: ProjectsButton,
      },
    ],
  },
  {
    label: "Build",
    items: [
      {
        name: "specialists",
        label: "Specialists",
        glyph: "SP",
        icon: SpecialistsButton,
      },
      {
        name: "playground",
        label: "Playground",
        glyph: "PL",
        icon: PlaygroundButton,
      },
      { name: "mass", label: "MASS", glyph: "MA" },
      { name: "decisions", label: "Decisions", glyph: "DC" },
      { name: "flow", label: "Flow", glyph: "FL", icon: FlowButton },
      { name: "studio", label: "Studio", glyph: "ST", icon: StudioButton },
    ],
  },
  {
    label: "Operate",
    items: [
      {
        name: "overview",
        label: "Overview",
        glyph: "OV",
        icon: OverviewButton,
      },
      { name: "pulse", label: "Pulse", glyph: "PU", icon: PulseButton },
      { name: "durable", label: "Durable tasks", glyph: "DU" },
      { name: "codeqa", label: "Code QA", glyph: "QA" },
      { name: "beliefs", label: "Beliefs", glyph: "BL" },
    ],
  },
]);

// A group with every item gated away is dropped entirely rather than rendering
// a heading over nothing.
const groups = computed(() =>
  allGroups.value
    .map((group) => ({
      ...group,
      items: group.items.filter((item) =>
        isNamedRouteGateOpen(router.getRoutes(), item.name, betaEnabled),
      ),
    }))
    .filter((group) => group.items.length > 0),
);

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
