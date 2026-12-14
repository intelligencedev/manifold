import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";

vi.mock("@/api/warpp", () => ({
  cancelRun: vi.fn(async () => {}),
  runSnapshot: vi.fn(),
  startRun: vi.fn(async () => ({ run_id: "r1", status: "running" })),
  streamRunEvents: vi.fn(() => () => {}),
}));

import { startRun, cancelRun, streamRunEvents, runSnapshot } from "@/api/warpp";
import { useWarppRun } from "@/stores/warppRun";
import type { WarppRunEvent } from "@/types/warpp";

function ev(partial: Partial<WarppRunEvent>): WarppRunEvent {
  return {
    run_id: "r1",
    sequence: 0,
    type: "",
    occurred_at: "",
    ...partial,
  };
}

describe("warppRun ingest", () => {
  beforeEach(() => setActivePinia(createPinia()));

  it("folds a scripted event sequence into node and run state", () => {
    const store = useWarppRun();
    store.ingest(ev({ type: "run_started", status: "running" }));
    store.ingest(ev({ type: "node_started", node_path: "tpl" }));
    store.ingest(
      ev({
        type: "node_completed",
        node_path: "tpl",
        outputs: { text: "about go" },
      }),
    );
    store.ingest(ev({ type: "node_skipped", node_path: "down" }));
    store.ingest(ev({ type: "run_completed", status: "completed_with_skips" }));

    expect(store.nodeStatus.tpl).toBe("completed");
    expect(store.nodeStatus.down).toBe("skipped");
    expect(store.nodeOutputs.tpl.text).toBe("about go");
    expect(store.status).toBe("completed_with_skips");
    expect(store.events).toHaveLength(5);
  });
});

describe("workflow execution ownership", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    setActivePinia(createPinia());
  });
  it("stops execution, waits for a cancellation and ignores a retired feed", async () => {
    const store = useWarppRun();
    const detach = vi.fn();
    vi.mocked(streamRunEvents).mockReturnValueOnce(detach);
    await store.start("first", {});
    const [, receive, end] = vi.mocked(streamRunEvents).mock.calls[0]!;
    await store.start("second", {});
    expect(startRun).toHaveBeenCalledTimes(1);
    await store.stop();
    expect(cancelRun).toHaveBeenCalledWith("r1");
    expect(store.pendingStop).toBe(true);
    expect(detach).not.toHaveBeenCalled();
    receive(ev({ type: "run_cancelled", sequence: 1 }));
    end(true);
    expect(store.status).toBe("cancelled");
    expect(store.pendingStop).toBe(false);
    vi.mocked(startRun).mockResolvedValueOnce({
      run_id: "r2",
      status: "running",
    });
    await store.start("second", {});
    receive(ev({ type: "run_completed", sequence: 2 }));
    expect(store.workflowId).toBe("second");
    expect(store.status).toBe("running");
    expect(store.events).toHaveLength(0);
  });
  it("recovers an interrupted timeline without submitting again", async () => {
    const store = useWarppRun();
    await store.start("first", {});
    const [, receive, end] = vi.mocked(streamRunEvents).mock.calls[0]!;
    const first = ev({ type: "run_started", sequence: 1 });
    receive(first);
    end(false);
    expect(store.interrupted).toBe(true);
    vi.mocked(runSnapshot).mockResolvedValueOnce({
      run_id: "r1",
      events: [first, ev({ type: "run_completed", sequence: 2 })],
      status: "completed",
    });
    await store.reconnect();
    expect(store.events).toHaveLength(2);
    expect(store.status).toBe("completed");
    expect(store.interrupted).toBe(false);
    expect(startRun).toHaveBeenCalledTimes(1);
  });
  it("keeps the stop control available after failure and detaches on disposal", async () => {
    const store = useWarppRun();
    const detach = vi.fn();
    vi.mocked(startRun).mockRejectedValueOnce(new Error("private detail"));
    await store.start("first", {});
    expect(store.error).toContain("start");
    expect(store.error).not.toContain("private");
    vi.mocked(streamRunEvents).mockReturnValueOnce(detach);
    await store.start("first", {});
    vi.mocked(cancelRun).mockRejectedValueOnce(new Error("private detail"));
    await store.stop();
    expect(store.pendingStop).toBe(false);
    expect(store.error).toContain("stop");
    store.$dispose();
    expect(detach).toHaveBeenCalledOnce();
    expect(cancelRun).toHaveBeenCalledOnce();
  });
});
