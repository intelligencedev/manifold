<template>
  <section id="chat-terminal" class="terminal-dock" aria-label="Chat terminal">
    <div class="terminal-toolbar">
      <strong>Local terminal</strong>
      <span class="truncate" :title="info?.directory">{{
        info ? info.shell + " · " + info.directory : error ? "" : "Opening…"
      }}</span>
      <span class="flex-1"></span>
      <button :disabled="!selected" @click="attachSelection">
        Add selection to chat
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
import { ChatTerminals, type TerminalInfo } from "@/lib/native";
const props = defineProps<{
  chat: string;
  scrollPositions: Map<string, number>;
}>();
const emit = defineEmits<{ hide: []; attach: [text: string] }>();
const screen = ref<HTMLElement>();
const info = ref<TerminalInfo>();
const selected = ref(false);
const done = ref(false);
const error = ref("");
let disposed = false,
  observer: ResizeObserver | undefined;
let term: Terminal | undefined;
function report(reason: unknown) {
  if (disposed) return;
  error.value = reason instanceof Error ? reason.message : String(reason);
}
function attachSelection() {
  const text = term?.getSelection();
  if (text) emit("attach", text);
}
async function end() {
  if (!info.value) return;
  try {
    await ChatTerminals.End(props.chat, info.value.id);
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
    const shell = await ChatTerminals.Open(
      props.chat,
      terminal.cols,
      terminal.rows,
    );
    if (disposed) return;
    info.value = shell;
    let writes: Promise<void> = Promise.resolve();
    terminal.onData((data) => {
      if (done.value) return;
      writes = writes
        .then(() => ChatTerminals.Write(props.chat, shell.id, data))
        .catch(report);
    });
    terminal.onSelectionChange(() => {
      selected.value = terminal.hasSelection();
    });
    terminal.onResize(({ cols, rows }) => {
      void ChatTerminals.Resize(props.chat, shell.id, cols, rows).catch(report);
    });
    observer = new ResizeObserver(() => fit.fit());
    observer.observe(screen.value);
    await ChatTerminals.Resize(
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
      const output = await ChatTerminals.Read(props.chat, shell.id, cursor);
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
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  padding: 0 0.75rem 0.5rem;
  background: #111318;
  color: #edece8;
}
.terminal-toolbar {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex-wrap: wrap;
  padding-block: 0.5rem;
  border-bottom: 1px solid rgb(var(--color-border));
  margin-bottom: 0.5rem;
  font-size: 0.75rem;
}
.terminal-toolbar button {
  white-space: nowrap;
}
.terminal-toolbar button:disabled {
  opacity: 0.45;
}
.terminal-toolbar button:enabled:hover {
  text-decoration: underline;
}
.terminal-screen {
  flex: 1;
  min-height: 0;
  overflow: hidden;
}
</style>
