import { defineStore } from "pinia";
import { ref, computed, onScopeDispose } from "vue";
import { startRun, streamRunEvents, cancelRun, runSnapshot } from "@/api/warpp";
import type { WarppRunEvent } from "@/types/warpp";

export const useWarppRun = defineStore("warppRun", () => {
  const runId = ref<string | null>(null);
  const status = ref<string>("");
  const events = ref<WarppRunEvent[]>([]);
  const nodeStatus = ref<Record<string, string>>({});
  const nodeOutputs = ref<Record<string, Record<string, unknown>>>({});
  const workflowId = ref("");
  const pendingStop = ref(false);
  const interrupted = ref(false);
  const reconnecting = ref(false);
  const error = ref("");
  const busy = computed(
    () => status.value === "starting" || status.value === "running",
  );
  let generation = 0;
  let detach: (() => void) | undefined;
  let sequence = 0;

  function reset(): void {
    ++generation;
    detach?.();
    detach = undefined;
    sequence = 0;
    runId.value = null;
    workflowId.value = "";
    status.value = "";
    pendingStop.value = interrupted.value = reconnecting.value = false;
    error.value = "";
    events.value = [];
    nodeStatus.value = {};
    nodeOutputs.value = {};
  }
  // Disposing the store releases the reader. Only an explicit Stop cancels work.
  onScopeDispose(reset);

  // ingest folds one event into node/run state. Exported for testing.
  function ingest(ev: WarppRunEvent): void {
    if (runId.value && ev.run_id !== runId.value) return;
    if (ev.sequence > 0) {
      if (ev.sequence <= sequence) return;
      sequence = ev.sequence;
    }
    events.value.push(ev);
    switch (ev.type) {
      case "node_started":
        if (ev.node_path) nodeStatus.value[ev.node_path] = "running";
        break;
      case "node_completed":
        if (ev.node_path) {
          nodeStatus.value[ev.node_path] = "completed";
          if (ev.outputs) nodeOutputs.value[ev.node_path] = ev.outputs;
        }
        break;
      case "node_failed":
        if (ev.node_path) nodeStatus.value[ev.node_path] = "failed";
        break;
      case "node_skipped":
        if (ev.node_path) nodeStatus.value[ev.node_path] = "skipped";
        break;
      case "node_retrying":
        if (ev.node_path) nodeStatus.value[ev.node_path] = "retrying";
        break;
      case "run_started":
        status.value = ev.status || "running";
        break;
      case "run_completed":
      case "run_failed":
      case "run_cancelled":
        pendingStop.value = false;
        error.value = "";
        status.value = ev.status || ev.type.replace("run_", "");
        break;
    }
  }

  function follow(id: string, current: number) {
    detach = streamRunEvents(
      id,
      (ev) => {
        if (current === generation) ingest(ev);
      },
      (complete) => {
        if (current !== generation) return;
        detach = undefined;
        interrupted.value = !complete && busy.value;
      },
    );
  }

  async function start(id: string, input: Record<string, unknown>) {
    if (busy.value) return;
    reset();
    const current = generation;
    workflowId.value = id;
    status.value = "starting";
    try {
      const resp = await startRun(id, input);
      if (current !== generation) return;
      runId.value = resp.run_id;
      status.value = resp.status;
      follow(resp.run_id, current);
    } catch {
      if (current !== generation) return;
      status.value = "";
      error.value =
        "Could not start this workflow. Check the saved workflow and inputs before retrying.";
    }
  }

  async function reconnect() {
    const id = runId.value;
    if (!id || !interrupted.value || reconnecting.value) return;
    const current = generation;
    reconnecting.value = true;
    error.value = "";
    try {
      const data = await runSnapshot(id);
      if (current !== generation) return;
      if (data.run_id !== id || !Array.isArray(data.events))
        throw new Error("invalid run history");
      for (const event of data.events) ingest(event);
      status.value = data.status;
      interrupted.value = false;
      if (busy.value) follow(id, current);
      else pendingStop.value = false;
    } catch {
      if (current === generation)
        error.value = "Could not reload this run. Retry the connection.";
    } finally {
      if (current === generation) reconnecting.value = false;
    }
  }

  async function stop() {
    const id = runId.value;
    if (!id || !busy.value || pendingStop.value) return;
    const current = generation;
    pendingStop.value = true;
    error.value = "";
    try {
      await cancelRun(id);
      if (current === generation && interrupted.value) await reconnect();
    } catch {
      if (current !== generation || !busy.value) return;
      pendingStop.value = false;
      error.value = "Could not stop this run. Retry or check the timeline.";
    }
  }

  return {
    runId,
    workflowId,
    pendingStop,
    interrupted,
    reconnecting,
    error,
    busy,
    reconnect,
    status,
    events,
    nodeStatus,
    nodeOutputs,
    ingest,
    start,
    stop,
  };
});
