<template>
  <div
    ref="element"
    class="relative h-full w-full touch-none select-none overflow-hidden rounded-1 bg-surface"
    role="group"
    aria-label="On-screen keyboard"
    @pointerdown="onPointerDown"
    @pointermove="onPointerMove"
    @pointerup="onPointerUp"
    @pointercancel="onPointerUp"
    @pointerleave="onPointerUp"
  >
    <div
      v-for="key in keys"
      :key="key.note"
      class="absolute top-0 border border-border"
      :class="[
        key.black
          ? 'z-10 h-[62%] rounded-b-1 bg-foreground'
          : 'h-full rounded-b-1 bg-surface-muted',
        sounding.includes(key.note)
          ? key.black
            ? 'bg-live'
            : 'bg-live/60'
          : '',
      ]"
      :style="{
        left: `${key.x * 100}%`,
        width: `${key.width * 100}%`,
      }"
      :data-note="key.note"
      aria-hidden="true"
    />
  </div>
</template>

<script setup lang="ts">
// A keyboard you can play with a pointer.
//
// The only input that works on a touch screen, and how a new user finds out the
// instrument makes a sound at all. All the state — which pointer holds which
// note, what a slide between keys means — lives in the source, where it is
// testable without a DOM; this component turns pixels into note numbers and
// nothing else.
import { computed, onBeforeUnmount, ref, watch } from "vue";

import { keyAt, layoutKeys, type OnScreenMidiSource } from "@/lib/studio/midi";

const props = withDefaults(
  defineProps<{
    source: OnScreenMidiSource;
    /** Inclusive MIDI note range. Two octaves from C3 by default. */
    from?: number;
    to?: number;
  }>(),
  { from: 60, to: 84 },
);

const element = ref<HTMLElement | null>(null);
const sounding = ref<number[]>([]);

const keys = computed(() => layoutKeys(props.from, props.to));

/** Fraction across the keyboard, or null when the element has no size yet. */
function positionOf(event: PointerEvent): number | null {
  const rect = element.value?.getBoundingClientRect();
  if (!rect || rect.width < 1) return null;
  return (event.clientX - rect.left) / rect.width;
}

function noteAt(event: PointerEvent): number | null {
  const x = positionOf(event);
  return x === null ? null : keyAt(keys.value, x);
}

function onPointerDown(event: PointerEvent): void {
  const note = noteAt(event);
  if (note === null) return;
  // Captured so a pointer that leaves the element still reports its release to
  // us — otherwise dragging off the keyboard leaves the note sounding.
  element.value?.setPointerCapture(event.pointerId);
  props.source.press(event.pointerId, note, velocityFor(event));
  refresh();
}

function onPointerMove(event: PointerEvent): void {
  // Only while held: a mouse moving across the keyboard with no button down is
  // not playing anything.
  if (event.buttons === 0) return;
  const note = noteAt(event);
  if (note === null) return;
  props.source.press(event.pointerId, note, velocityFor(event));
  refresh();
}

function onPointerUp(event: PointerEvent): void {
  props.source.release(event.pointerId);
  refresh();
}

/**
 * Velocity from where the key was struck.
 *
 * Lower on the key is louder, which is how a weighted keyboard behaves and how
 * every other on-screen keyboard reads. Falls back to a firm middle value when
 * the element has no height yet.
 */
function velocityFor(event: PointerEvent): number {
  const rect = element.value?.getBoundingClientRect();
  if (!rect || rect.height < 1) return 100;
  const depth = (event.clientY - rect.top) / rect.height;
  return 40 + Math.max(0, Math.min(1, depth)) * 87;
}

function refresh(): void {
  sounding.value = props.source.soundingNotes();
}

// A note held while the component goes away would sound forever.
onBeforeUnmount(() => {
  props.source.allNotesOff();
  refresh();
});

watch(
  () => props.source,
  (next, previous) => {
    previous?.allNotesOff();
    refresh();
  },
);
</script>
