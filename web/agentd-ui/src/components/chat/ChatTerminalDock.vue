<template>
  <section
    ref="dock"
    class="terminal-dock chat-content-column"
    aria-label="Chat terminal"
    :style="{ height: expanded ? '70%' : height + 'px' }"
  >
    <div
      class="terminal-grip"
      role="separator"
      aria-label="Terminal height"
      aria-orientation="horizontal"
      :aria-valuenow="height"
      tabindex="0"
      @pointerdown="startDrag"
      @pointermove="drag"
      @pointerup="dragging = false"
      @lostpointercapture="dragging = false"
      @keydown.up.prevent="setHeight(height + 24)"
      @keydown.down.prevent="setHeight(height - 24)"
    />
    <div class="terminal-toolbar">
      <strong>Local terminal</strong>
      <span class="truncate" :title="info?.directory">{{
        info ? info.shell + " · " + info.directory : error ? "" : "Opening…"
      }}</span>
      <span class="flex-1"></span>
      <button v-if="selected" @click="attachSelection">
        Add selection to chat
      </button>
      <button @click="expanded = !expanded">
        {{ expanded ? "Restore" : "Expand" }}
      </button>
      <button @click="emit('hide')">Hide</button>
      <button v-if="info" @click="end">
        {{ done ? "Close" : "End terminal" }}
      </button>
    </div>
    <div v-if="error" role="alert">{{ error }}</div>
    <div v-if="done" role="status">Shell exited</div>
    <div ref="screen" class="terminal-screen" />
  </section>
</template>
<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref } from "vue";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import type { TerminalBridge, TerminalInfo } from "@/lib/desktopTerminal";
const props = defineProps<{
  chat: string;
  bridge: TerminalBridge;
  scrollPositions: Map<string, number>;
}>();
const emit = defineEmits<{ hide: []; attach: [text: string] }>();
const screen = ref<HTMLElement>();
const dock = ref<HTMLElement>();
const info = ref<TerminalInfo>();
const height = ref(270),
  expanded = ref(false),
  selected = ref(false),
  done = ref(false),
  error = ref("");
let dragging = false,
  startY = 0,
  startHeight = 0;
let disposed = false,
  observer: ResizeObserver | undefined;
let term: Terminal | undefined;
function setHeight(value: number) {
  expanded.value = false;
  height.value = Math.max(
    120,
    Math.min(value, (dock.value?.parentElement?.clientHeight ?? 640) * 0.7),
  );
}
function startDrag(event: PointerEvent) {
  dragging = true;
  startY = event.clientY;
  startHeight = dock.value?.clientHeight ?? height.value;
  (event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
}
function drag(event: PointerEvent) {
  if (dragging) setHeight(startHeight + startY - event.clientY);
}
function report(reason: unknown) {
  if (!disposed) error.value = String(reason);
}
function attachSelection() {
  const text = term?.getSelection();
  if (text) emit("attach", text);
}
async function end() {
  if (!info.value) return;
  try {
    await props.bridge.End(props.chat, info.value.id);
    props.scrollPositions.delete(info.value.id);
    info.value = undefined;
    emit("hide");
  } catch (e) {
    report(e);
  }
}
onMounted(async () => {
  if (!screen.value) return;
  const terminal = new Terminal({
    cursorBlink: true,
    scrollback: 3000,
    fontSize: 13,
    theme: { background: "#111318", foreground: "#edece8" },
  });
  term = terminal;
  const fit = new FitAddon();
  terminal.loadAddon(fit);
  terminal.open(screen.value);
  fit.fit();
  try {
    const shell = await props.bridge.Open(
      props.chat,
      terminal.cols,
      terminal.rows,
    );
    if (disposed) return;
    info.value = shell;
    let writes = Promise.resolve();
    terminal.onData((data) => {
      if (done.value) return;
      writes = writes
        .then(() => props.bridge.Write(props.chat, shell.id, data))
        .catch(report);
    });
    terminal.onSelectionChange(() => {
      selected.value = terminal.hasSelection();
    });
    terminal.onResize(({ cols, rows }) => {
      void props.bridge.Resize(props.chat, shell.id, cols, rows).catch(report);
    });
    observer = new ResizeObserver(() => fit.fit());
    observer.observe(screen.value);
    await props.bridge.Resize(
      props.chat,
      shell.id,
      terminal.cols,
      terminal.rows,
    );
    if (disposed) return;
    terminal.focus();
    let cursor = 0;
    let restoreLine = props.scrollPositions.get(shell.id);
    while (!disposed) {
      const output = await props.bridge.Read(props.chat, shell.id, cursor);
      if (disposed) return;
      if (output.truncated) terminal.writeln("[Older terminal output expired]");
      if (output.data) {
        const bytes = Uint8Array.from(atob(output.data), (c) =>
          c.charCodeAt(0),
        );
        await new Promise<void>((resolve) => terminal.write(bytes, resolve));
      }
      if (output.truncated) restoreLine = undefined;
      if (restoreLine !== undefined && !output.more) {
        terminal.scrollToLine(restoreLine);
        restoreLine = undefined;
      }
      cursor = output.next;
      if (output.done) {
        done.value = true;
        break;
      }
    }
  } catch (e) {
    report(e);
  }
});
onBeforeUnmount(() => {
  disposed = true;
  observer?.disconnect();
  if (info.value && term) {
    const buffer = term.buffer.active;
    if (buffer.viewportY < buffer.baseY)
      props.scrollPositions.set(info.value.id, buffer.viewportY);
    else props.scrollPositions.delete(info.value.id);
  }
  term?.dispose();
});
</script>
<style scoped>
.terminal-dock {
  display: flex;
  flex-direction: column;
  flex-shrink: 0;
  min-height: 120px;
  max-height: 70%;
  padding: 0 0.75rem 0.5rem;
  background: #111318;
  color: #edece8;
  border: 1px solid rgb(var(--color-border));
  border-radius: 0.5rem;
}
.terminal-grip {
  height: 6px;
  cursor: ns-resize;
  touch-action: none;
}
.terminal-grip:hover,
.terminal-grip:focus-visible {
  background: #a38957;
}
.terminal-toolbar {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  min-height: 30px;
  font-size: 0.75rem;
}
.terminal-toolbar button {
  white-space: nowrap;
}
.terminal-toolbar button:hover {
  text-decoration: underline;
}
.terminal-screen {
  flex: 1;
  min-height: 0;
  overflow: hidden;
}
</style>
