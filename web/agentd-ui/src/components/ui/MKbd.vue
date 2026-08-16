<template>
  <span class="inline-flex items-center gap-0.5" :aria-label="accessibleLabel">
    <kbd
      v-for="(key, index) in rendered"
      :key="`${key}-${index}`"
      aria-hidden="true"
      class="data inline-flex min-w-[18px] items-center justify-center rounded-[var(--r-chip)] border border-[rgb(var(--line-strong))] bg-surface-muted px-1 py-px text-[10px] leading-4 text-muted-foreground"
      >{{ key }}</kbd
    >
  </span>
</template>

<script lang="ts">
const MAC_GLYPHS: Record<string, string> = {
  mod: "⌘",
  cmd: "⌘",
  command: "⌘",
  meta: "⌘",
  alt: "⌥",
  option: "⌥",
  shift: "⇧",
  ctrl: "⌃",
  control: "⌃",
};

const OTHER_LABELS: Record<string, string> = {
  mod: "Ctrl",
  cmd: "Ctrl",
  command: "Ctrl",
  meta: "Ctrl",
  alt: "Alt",
  option: "Alt",
  shift: "Shift",
  ctrl: "Ctrl",
  control: "Ctrl",
};

const NAMED_KEYS: Record<string, string> = {
  enter: "↵",
  return: "↵",
  escape: "Esc",
  esc: "Esc",
  backspace: "⌫",
  delete: "⌦",
  tab: "⇥",
  space: "Space",
  up: "↑",
  down: "↓",
  left: "←",
  right: "→",
  arrowup: "↑",
  arrowdown: "↓",
  arrowleft: "←",
  arrowright: "→",
};

// Guarded so SSR-less builds and jsdom (which reports an empty platform in
// some setups) never throw while probing the host.
export function isApplePlatform(): boolean {
  if (typeof navigator === "undefined") return false;
  const platform =
    (navigator as Navigator & { userAgentData?: { platform?: string } })
      .userAgentData?.platform ??
    navigator.platform ??
    "";
  const source = `${platform} ${navigator.userAgent ?? ""}`;
  return /mac|iphone|ipad|ipod/i.test(source);
}

export function formatKey(key: string, apple: boolean): string {
  const trimmed = key.trim();
  if (!trimmed) return "";
  const lower = trimmed.toLowerCase();
  if (apple && lower in MAC_GLYPHS) return MAC_GLYPHS[lower];
  if (!apple && lower in OTHER_LABELS) return OTHER_LABELS[lower];
  if (lower in NAMED_KEYS) return NAMED_KEYS[lower];
  return trimmed.length === 1 ? trimmed.toUpperCase() : trimmed;
}

const APPLE_NAMES: Record<string, string> = {
  mod: "Command",
  cmd: "Command",
  command: "Command",
  meta: "Command",
  alt: "Option",
  option: "Option",
};

export function describeKey(key: string, apple: boolean): string {
  const lower = key.trim().toLowerCase();
  if (apple && lower in APPLE_NAMES) return APPLE_NAMES[lower];
  if (lower in OTHER_LABELS) return OTHER_LABELS[lower];
  if (lower in NAMED_KEYS) return key.trim();
  return key.trim().length === 1 ? key.trim().toUpperCase() : key.trim();
}
</script>

<script setup lang="ts">
import { computed } from "vue";

const props = defineProps<{
  keys: string[] | string;
}>();

const apple = isApplePlatform();

const parts = computed(() => {
  const raw = Array.isArray(props.keys) ? props.keys : props.keys.split("+");
  return raw.map((key) => key.trim()).filter(Boolean);
});

const rendered = computed(() =>
  parts.value.map((key) => formatKey(key, apple)).filter(Boolean),
);

const accessibleLabel = computed(() =>
  parts.value.map((key) => describeKey(key, apple)).join(" plus "),
);
</script>
