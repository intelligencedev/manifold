<template>
  <div
    v-if="visible"
    class="chat-markdown response-text-part"
    :class="{ 'is-streaming': streaming }"
    v-html="html"
  ></div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";

const props = defineProps<{
  text: string;
  streaming: boolean;
  immediate: boolean;
  render: (text: string, streaming: boolean) => string;
}>();
const emit = defineEmits<{ progress: [] }>();

// Start with existing history in full. Only new appends to this message
// participate in pacing. The store and copy actions always have the real text.
const visible = ref(props.text);
// Reparse Markdown only when the displayed prefix changes, even on a
// high-throughput stream that delivers several deltas per animation frame.
const html = computed(() =>
  props.render(
    visible.value,
    props.streaming || visible.value.length < props.text.length,
  ),
);
let frame: number | undefined;
let lastArrival: number | undefined;
let lastPaint = 0;
let cadence = 90;
let deadline = 0;
let cursor = 0;
let offset = 0;
let pending: Intl.Segments | undefined;
let segmenter: Intl.Segmenter | undefined;
let motion: MediaQueryList | undefined;

function cancel() {
  if (frame !== undefined) cancelAnimationFrame(frame);
  frame = undefined;
}

function finish() {
  cancel();
  pending = undefined;
  lastArrival = undefined;
  cadence = 90;
  visible.value = props.text;
}

function paint() {
  frame = undefined;
  const now = performance.now();
  const elapsed = now - lastPaint;
  if (now >= deadline || document.hidden || motion?.matches || !pending) {
    finish();
    emit("progress");
    return;
  }

  // Spend a fraction of the remaining backlog, not a fixed token count.
  // Keep fractional progress when deltas arrive faster than display frames.
  const end = props.text.length;
  cursor += (end - cursor) * (elapsed / (deadline - lastPaint));
  lastPaint = now;
  const boundary = pending.containing(Math.floor(cursor) - offset);
  const next = boundary ? offset + boundary.index : end;
  if (next > visible.value.length) {
    visible.value = props.text.slice(0, next);
    emit("progress");
  }
  frame = requestAnimationFrame(paint);
}

watch(
  () => [props.text, props.streaming, props.immediate] as const,
  ([text, streaming, immediate], [previous, wasStreaming]) => {
    if (
      immediate ||
      !wasStreaming ||
      !text.startsWith(previous) ||
      (!streaming && frame === undefined) ||
      document.hidden ||
      typeof Intl.Segmenter !== "function"
    ) {
      finish();
      return;
    }
    motion ??= window.matchMedia?.("(prefers-reduced-motion: reduce)");
    if (motion?.matches) {
      finish();
      return;
    }

    const now = performance.now();
    if (text !== previous) {
      // Smooth the measured delivery interval. Ignore long pauses for tools
      // and cap the time a single burst can stay behind the network.
      const interval = now - (lastArrival ?? now);
      if (interval > 600) cadence = 90;
      else if (interval > 0)
        cadence += 0.35 * (Math.min(interval, 220) - cadence);
      lastArrival = now;
      deadline = now + Math.min(180, Math.max(42, cadence * 1.15));

      segmenter ??= new Intl.Segmenter(undefined, { granularity: "grapheme" });
      offset = visible.value.length;
      pending = segmenter.segment(text.slice(offset));
      if (frame === undefined) {
        // Give immediate feedback on the first character, including after
        // a pause, without slicing an emoji or combining sequence in half.
        visible.value = text.slice(
          0,
          offset + (pending.containing(0)?.segment.length ?? 0),
        );
        cursor = visible.value.length;
        lastPaint = now;
      }
    }
    if (visible.value === text) {
      pending = undefined;
      return;
    }
    if (!streaming) deadline = Math.min(deadline, now + 75);
    frame ??= requestAnimationFrame(paint);
  },
);
onBeforeUnmount(cancel);
</script>
