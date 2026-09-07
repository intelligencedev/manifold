import { beforeEach, describe, expect, it, vi } from "vitest";

import type { StudioServerEvent } from "@/api/studio";
import { applyOps, type Op } from "@/lib/studio/model";
import { createStudioHistory } from "@/stores/studio/studioHistory";
import { createStudioSync } from "@/stores/studio/studioSync";
import type { StudioDocument } from "@/types/studio";

// A minimal but valid song. The reducer validates its result, so a document
// that failed validation would make every test fail for the wrong reason.
function song(name = "Fixture"): StudioDocument {
  return {
    schema: 1,
    id: "song-1",
    name,
    manifold_project_id: "mp-1",
    settings: {
      sample_rate: 48000,
      ppq: 960,
      key: { root: 0, scale: "major" },
      loop: { start_tick: 0, end_tick: 0, enabled: false },
    },
    tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
    time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
    tracks: [],
    graph: { nodes: [], edges: [] },
    arrangement: { clips: [], markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: {} },
    meta: { version: 1 },
  };
}

function renameOp(name: string): Op {
  return { op: "project.rename", args: { name } };
}

function conflictError() {
  return { isAxiosError: true, response: { status: 409 } };
}

interface Harness {
  applied: { ops: Op[]; baseVersion: number; origin: string }[];
  serverDoc: StudioDocument;
  serverVersion: number;
  applyImpl: (...args: never[]) => unknown;
}

function makeApi(
  state: Harness,
  onStream?: (fn: (e: StudioServerEvent) => void) => void,
) {
  return {
    apply: vi.fn(
      async (id: string, baseVersion: number, ops: Op[], origin: string) => {
        state.applied.push({ ops, baseVersion, origin });
        state.serverVersion += 1;
        // The fake server applies what it acknowledges. Without this a refetch
        // returns a document missing every edit the client already sent, so a
        // resync test cannot tell a real loss from the harness's own amnesia.
        state.serverDoc = applyOps(state.serverDoc, ...ops).doc;
        return {
          version: state.serverVersion,
          name: "x",
          inverse: [] as Op[],
          origin,
        };
      },
    ),
    fetch: vi.fn(async () => ({
      id: "song-1",
      name: state.serverDoc.name,
      version: state.serverVersion,
      document: state.serverDoc,
      created_at: "",
      updated_at: "",
      manifold_project_id: "mp-1",
    })),
    stream: vi.fn((_id: string, onEvent: (e: StudioServerEvent) => void) => {
      onStream?.(onEvent);
      return () => {};
    }),
  } as never;
}

function newSync(
  state: Harness,
  onStream?: (fn: (e: StudioServerEvent) => void) => void,
) {
  const history = createStudioHistory();
  const sync = createStudioSync({
    history,
    api: makeApi(state, onStream),
    debounceMs: 0,
    origin: "me",
  });
  return { history, sync };
}

function freshState(): Harness {
  return {
    applied: [],
    serverDoc: song(),
    serverVersion: 1,
    applyImpl: () => undefined,
  };
}

describe("studio sync", () => {
  it("waits for an outstanding snapshot before an explicit flush", async () => {
    const state = freshState();
    const api = makeApi(state) as unknown as Parameters<
      typeof createStudioSync
    >[0]["api"];
    const sync = createStudioSync({
      history: createStudioHistory(),
      api,
      debounceMs: 60000,
    });
    await sync.open("song-1");
    let release!: (
      value: Awaited<ReturnType<NonNullable<typeof api>["fetch"]>>,
    ) => void;
    vi.mocked(api!.fetch).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          release = resolve;
        }),
    );
    const snapshot = sync.resync();
    sync.edit([renameOp("latest")], { label: "Rename" });
    const saving = sync.flush();
    expect(api!.apply).not.toHaveBeenCalled();
    release({
      id: "song-1",
      document: state.serverDoc,
      version: 1,
      name: "Fixture",
      created_at: "",
      updated_at: "",
      manifold_project_id: "mp-1",
    });
    await snapshot;
    await saving;
    expect(api!.apply).toHaveBeenCalledTimes(1);
    expect(state.serverDoc.name).toBe("latest");
    await sync.close();
  });
  let state: Harness;

  beforeEach(() => {
    state = freshState();
  });

  it("applies an edit locally before the server responds", async () => {
    const { sync } = newSync(state);
    await sync.open("song-1");

    sync.edit([renameOp("Optimistic")], { label: "Rename" });

    // The point of running the same reducer on both sides: no round trip.
    expect(sync.doc.value?.name).toBe("Optimistic");
    expect(sync.pendingCount()).toBe(1);
  });

  it("sends pending operations with the base version and origin", async () => {
    const { sync } = newSync(state);
    await sync.open("song-1");

    sync.edit([renameOp("A")], { label: "Rename" });
    await sync.flush();

    expect(state.applied).toHaveLength(1);
    expect(state.applied[0].baseVersion).toBe(1);
    expect(state.applied[0].origin).toBe("me");
    expect(sync.version.value).toBe(2);
    expect(sync.pendingCount()).toBe(0);
  });

  it("coalesces several edits into one write", async () => {
    const { sync } = newSync(state);
    await sync.open("song-1");

    // A fader drag: many operations, one request.
    sync.edit([renameOp("A")], { label: "Rename", coalesceKey: "name" });
    sync.edit([renameOp("B")], { label: "Rename", coalesceKey: "name" });
    sync.edit([renameOp("C")], { label: "Rename", coalesceKey: "name" });
    await sync.flush();

    expect(state.applied).toHaveLength(1);
    expect(state.applied[0].ops).toHaveLength(3);
  });

  // The bug behind "I delete a node, add another, and the deleted one comes
  // back". Reported from the running app; the pure layers were all correct.
  it("does not lose an in-flight batch when a remote event arrives", async () => {
    const history = createStudioHistory();
    let deliver: (event: StudioServerEvent) => void = () => {};
    const api = makeApi(state, (fn) => {
      deliver = fn;
    }) as unknown as { apply: ReturnType<typeof vi.fn> };

    // The server takes a moment to answer, which is the window the bug lives
    // in: `flush` has taken the batch out of `pending` and is awaiting.
    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const realApply = api.apply.getMockImplementation()!;
    api.apply.mockImplementation(async (...args: never[]) => {
      await held;
      return realApply(...args);
    });

    const sync = createStudioSync({ history, api: api as never });
    await sync.open("song-1");

    // The document the server would return if asked right now: it does not
    // have the edit, because the server has not applied it yet.
    sync.edit([renameOp("Renamed")], { label: "Rename" });
    expect(sync.doc.value!.name).toBe("Renamed");

    // Started, not awaited: the point is what happens while it is in flight.
    const flushing = sync.flush().catch(() => {});
    await Promise.resolve();

    // Another client's edit lands while ours is in flight.
    deliver({
      type: "op_applied",
      version: state.serverVersion + 5,
      origin: "someone-else",
      ops: [],
    } as StudioServerEvent);

    expect(api.apply).toHaveBeenCalledTimes(1);
    const fetchesBefore = (
      api as unknown as { fetch: ReturnType<typeof vi.fn> }
    ).fetch.mock.calls.length;

    release();
    await flushing;
    await new Promise((resolve) => setTimeout(resolve, 0));
    await sync.flush().catch(() => {});
    await new Promise((resolve) => setTimeout(resolve, 0));

    // The rename was applied locally and sent. Losing it here is exactly the
    // reported symptom: an edit that was made, and appears to un-happen.
    expect(sync.doc.value!.name).toBe("Renamed");
    // The remote event must actually have provoked a refetch, or this test is
    // green because nothing happened.
    expect(
      (api as unknown as { fetch: ReturnType<typeof vi.fn> }).fetch.mock.calls
        .length,
    ).toBeGreaterThan(fetchesBefore);
  });

  it("keeps an in-flight batch when resync is called directly", async () => {
    // The deferral covers a resync provoked by a remote event, but `resync` is
    // also a button: the UI offers it, and a user can press it at any moment —
    // including while a write is in flight. The batch has to survive that too.
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      apply: ReturnType<typeof vi.fn>;
    };

    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const realApply = api.apply.getMockImplementation()!;
    api.apply.mockImplementation(async (...args: never[]) => {
      await held;
      return realApply(...args);
    });

    const sync = createStudioSync({ history, api: api as never });
    await sync.open("song-1");
    sync.edit([renameOp("Renamed")], { label: "Rename" });

    const flushing = sync.flush().catch(() => {});
    await Promise.resolve();

    // A direct resync waits behind the write instead of fetching stale state
    // and replaying the same batch while the server is still committing it.
    const syncing = sync.resync();
    await Promise.resolve();
    expect(
      (api as unknown as { fetch: ReturnType<typeof vi.fn> }).fetch,
    ).toHaveBeenCalledTimes(1);
    release();
    await Promise.all([flushing, syncing]);
    expect(sync.doc.value!.name).toBe("Renamed");
  });

  it("finishes a deferred resync before draining the next write", async () => {
    let emit: ((event: StudioServerEvent) => void) | undefined;
    const history = createStudioHistory();
    const api = makeApi(state, (fn) => {
      emit = fn;
    }) as unknown as {
      apply: ReturnType<typeof vi.fn>;
      fetch: ReturnType<typeof vi.fn>;
    };

    let releaseApply: () => void = () => {};
    const applyHeld = new Promise<void>((resolve) => {
      releaseApply = resolve;
    });
    const realApply = api.apply.getMockImplementation()!;
    api.apply.mockImplementationOnce(async (...args: never[]) => {
      await applyHeld;
      return realApply(...args);
    });

    let releaseFetch: () => void = () => {};
    const fetchHeld = new Promise<void>((resolve) => {
      releaseFetch = resolve;
    });
    const realFetch = api.fetch.getMockImplementation()!;

    const sync = createStudioSync({
      history,
      api: api as never,
      debounceMs: 60_000,
      origin: "me",
    });
    await sync.open("song-1");
    api.fetch.mockImplementationOnce(async (...args: never[]) => {
      await fetchHeld;
      return realFetch(...args);
    });

    sync.edit([renameOp("First")], { label: "Rename" });
    const draining = sync.drain();
    await vi.waitFor(() => expect(api.apply).toHaveBeenCalledTimes(1));

    sync.edit([renameOp("Second")], { label: "Rename" });
    emit?.({
      type: "op_applied",
      version: 9,
      ops: [],
      origin: "other-client",
      at: "",
    });

    releaseApply();
    await vi.waitFor(() => expect(api.fetch).toHaveBeenCalledTimes(2));
    expect(api.apply).toHaveBeenCalledTimes(1);

    releaseFetch();
    await draining;

    expect(api.apply).toHaveBeenCalledTimes(2);
    expect(state.applied.map(({ ops }) => ops)).toEqual([
      [renameOp("First")],
      [renameOp("Second")],
    ]);
    expect(sync.doc.value?.name).toBe("Second");
  });

  it("marks queued edits as saving during the debounce", async () => {
    const history = createStudioHistory();
    const sync = createStudioSync({
      history,
      api: makeApi(state),
      debounceMs: 60_000,
      origin: "me",
    });
    await sync.open("song-1");

    sync.edit([renameOp("Queued")], { label: "Rename" });

    expect(sync.state.value).toBe("saving");
    await sync.close();
  });

  it("keeps unacknowledged operations when a write fails", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      apply: ReturnType<typeof vi.fn>;
    };
    api.apply.mockRejectedValue(new Error("network down"));

    const sync = createStudioSync({
      history,
      api: api as never,
      debounceMs: 0,
      origin: "me",
    });
    await sync.open("song-1");

    sync.edit([renameOp("A")], { label: "Rename" });
    await expect(sync.flush()).rejects.toThrow("network down");

    // Losing these would leave the client showing an edit the server never got.
    expect(sync.pendingCount()).toBe(1);
    expect(sync.state.value).toBe("error");
    expect(sync.lastError.value).toContain("network down");
    expect(sync.doc.value?.name).toBe("A");
  });

  it("drains a pending save before close clears the document", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      apply: ReturnType<typeof vi.fn>;
    };
    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const realApply = api.apply.getMockImplementation()!;
    api.apply.mockImplementation(async (...args: never[]) => {
      await held;
      return realApply(...args);
    });
    const sync = createStudioSync({
      history,
      api: api as never,
      debounceMs: 60_000,
      origin: "me",
    });
    await sync.open("song-1");
    sync.edit([renameOp("Saved on close")], { label: "Rename" });

    const closing = sync.close();
    await vi.waitFor(() => expect(api.apply).toHaveBeenCalledTimes(1));

    expect(sync.doc.value?.name).toBe("Saved on close");
    expect(sync.hasUnsaved()).toBe(true);

    release();
    await closing;

    expect(state.serverDoc.name).toBe("Saved on close");
    expect(sync.doc.value).toBeNull();
    expect(sync.hasUnsaved()).toBe(false);
  });

  it("waits for an in-flight save before close clears the document", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      apply: ReturnType<typeof vi.fn>;
    };
    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const realApply = api.apply.getMockImplementation()!;
    api.apply.mockImplementation(async (...args: never[]) => {
      await held;
      return realApply(...args);
    });
    const sync = createStudioSync({ history, api: api as never, origin: "me" });
    await sync.open("song-1");
    sync.edit([renameOp("In flight")], { label: "Rename" });
    const saving = sync.flush();
    await vi.waitFor(() => expect(api.apply).toHaveBeenCalledTimes(1));

    const closing = sync.close();
    await Promise.resolve();
    expect(sync.doc.value?.name).toBe("In flight");

    release();
    await Promise.all([saving, closing]);
    expect(sync.doc.value).toBeNull();
  });

  it("waits for an outstanding resync before close clears the document", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      fetch: ReturnType<typeof vi.fn>;
    };
    const realFetch = api.fetch.getMockImplementation()!;
    const sync = createStudioSync({ history, api: api as never, origin: "me" });
    await sync.open("song-1");

    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    api.fetch.mockImplementationOnce(async (...args: never[]) => {
      await held;
      return realFetch(...args);
    });

    const syncing = sync.resync();
    await vi.waitFor(() => expect(api.fetch).toHaveBeenCalledTimes(2));
    const closing = sync.close();
    await Promise.resolve();
    expect(sync.doc.value).not.toBeNull();

    release();
    await Promise.all([syncing, closing]);
    expect(sync.doc.value).toBeNull();
  });

  it("rejects close when an outstanding resync fails", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      fetch: ReturnType<typeof vi.fn>;
    };
    const sync = createStudioSync({ history, api: api as never, origin: "me" });
    await sync.open("song-1");

    let rejectFetch: (error: Error) => void = () => {};
    api.fetch.mockImplementationOnce(
      () =>
        new Promise((_resolve, reject) => {
          rejectFetch = reject;
        }),
    );

    const syncing = sync.resync();
    const syncFailed = expect(syncing).rejects.toThrow("resync failed");
    await vi.waitFor(() => expect(api.fetch).toHaveBeenCalledTimes(2));
    const closing = sync.close();
    const closeFailed = expect(closing).rejects.toThrow("resync failed");

    rejectFetch(new Error("resync failed"));
    await Promise.all([syncFailed, closeFailed]);

    expect(sync.doc.value).not.toBeNull();
    expect(sync.projectId.value).toBe("song-1");
    expect(sync.state.value).toBe("error");
    expect(sync.lastError.value).toContain("resync failed");
  });

  it("clears a debounce scheduled by edits queued during close drain", async () => {
    vi.useFakeTimers();
    try {
      const history = createStudioHistory();
      const api = makeApi(state) as unknown as {
        apply: ReturnType<typeof vi.fn>;
      };
      let release: () => void = () => {};
      const held = new Promise<void>((resolve) => {
        release = resolve;
      });
      const realApply = api.apply.getMockImplementation()!;
      api.apply.mockImplementationOnce(async (...args: never[]) => {
        await held;
        return realApply(...args);
      });
      const sync = createStudioSync({
        history,
        api: api as never,
        debounceMs: 400,
        origin: "me",
      });
      await sync.open("song-1");
      sync.edit([renameOp("First")], { label: "Rename" });

      const closing = sync.close();
      await Promise.resolve();
      await Promise.resolve();
      expect(api.apply).toHaveBeenCalledTimes(1);

      sync.edit([renameOp("Second")], { label: "Rename" });
      release();
      await closing;
      expect(api.apply).toHaveBeenCalledTimes(2);

      await vi.advanceTimersByTimeAsync(400);
      expect(api.apply).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("rejects close and preserves the document and operations on save failure", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      apply: ReturnType<typeof vi.fn>;
    };
    api.apply.mockRejectedValue(new Error("network down"));
    const sync = createStudioSync({
      history,
      api: api as never,
      debounceMs: 60_000,
      origin: "me",
    });
    await sync.open("song-1");
    sync.edit([renameOp("Keep me")], { label: "Rename" });

    await expect(sync.close()).rejects.toThrow("network down");

    expect(sync.doc.value?.name).toBe("Keep me");
    expect(sync.projectId.value).toBe("song-1");
    expect(sync.pendingCount()).toBe(1);
    expect(sync.hasUnsaved()).toBe(true);
  });

  it("awaits close before switching projects", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      apply: ReturnType<typeof vi.fn>;
      fetch: ReturnType<typeof vi.fn>;
    };
    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const realApply = api.apply.getMockImplementation()!;
    api.apply.mockImplementation(async (...args: never[]) => {
      await held;
      return realApply(...args);
    });
    api.fetch.mockImplementation(async (id: string) => ({
      id,
      name: id,
      version: state.serverVersion,
      document: { ...state.serverDoc, id, name: id },
      created_at: "",
      updated_at: "",
      manifold_project_id: "mp-1",
    }));
    const sync = createStudioSync({
      history,
      api: api as never,
      debounceMs: 60_000,
      origin: "me",
    });
    await sync.open("song-1");
    sync.edit([renameOp("Save first")], { label: "Rename" });

    const opening = sync.open("song-2");
    await vi.waitFor(() => expect(api.apply).toHaveBeenCalledTimes(1));
    expect(api.fetch).toHaveBeenCalledTimes(1);
    expect(sync.projectId.value).toBe("song-1");

    release();
    await opening;
    expect(api.fetch).toHaveBeenCalledTimes(2);
    expect(sync.projectId.value).toBe("song-2");
    expect(sync.doc.value?.name).toBe("song-2");
  });

  it("does not switch projects when saving the current one fails", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      apply: ReturnType<typeof vi.fn>;
      fetch: ReturnType<typeof vi.fn>;
    };
    api.apply.mockRejectedValue(new Error("network down"));
    const sync = createStudioSync({
      history,
      api: api as never,
      debounceMs: 60_000,
      origin: "me",
    });
    await sync.open("song-1");
    sync.edit([renameOp("Keep me")], { label: "Rename" });

    await expect(sync.open("song-2")).rejects.toThrow("network down");

    expect(api.fetch).toHaveBeenCalledTimes(1);
    expect(sync.projectId.value).toBe("song-1");
    expect(sync.doc.value?.name).toBe("Keep me");
    expect(sync.hasUnsaved()).toBe(true);
  });

  it("lets the newest concurrent open win", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      fetch: ReturnType<typeof vi.fn>;
    };
    api.fetch.mockImplementation(async (id: string) => ({
      id,
      name: id,
      version: state.serverVersion,
      document: { ...state.serverDoc, id, name: id },
      created_at: "",
      updated_at: "",
      manifold_project_id: "mp-1",
    }));
    const sync = createStudioSync({ history, api: api as never, origin: "me" });

    const first = sync.open("song-1");
    const second = sync.open("song-2");
    await Promise.all([first, second]);

    expect(sync.projectId.value).toBe("song-2");
    expect(sync.doc.value?.name).toBe("song-2");
    expect(api.fetch).toHaveBeenCalledTimes(1);
    expect(api.fetch).toHaveBeenCalledWith("song-2");
  });

  it("resyncs and replays pending work after a conflict", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      apply: ReturnType<typeof vi.fn>;
      fetch: ReturnType<typeof vi.fn>;
      stream: ReturnType<typeof vi.fn>;
    };
    // First write conflicts; the retry succeeds.
    api.apply
      .mockRejectedValueOnce(conflictError())
      .mockImplementation(async (_id, _base, ops: Op[], origin: string) => {
        state.applied.push({ ops, baseVersion: 99, origin });
        state.serverVersion += 1;
        return { version: state.serverVersion, name: "x", inverse: [], origin };
      });

    const sync = createStudioSync({
      history,
      api: api as never,
      debounceMs: 0,
      origin: "me",
    });
    await sync.open("song-1");

    // Another client moved the document on in the meantime.
    state.serverDoc = song("Someone else's edit");
    state.serverVersion = 7;

    sync.edit([renameOp("Mine")], { label: "Rename" });
    await sync.flush();

    // The local document is rebuilt from the server, then our unacknowledged
    // edit is replayed on top of it.
    expect(api.fetch).toHaveBeenCalled();
    expect(sync.doc.value?.name).toBe("Mine");
    expect(sync.version.value).toBeGreaterThanOrEqual(7);
  });

  it("drops a pending operation that no longer applies, and reports it", async () => {
    const { sync } = newSync(state);
    await sync.open("song-1");

    // Queue an edit against a clip that the server document does not have.
    sync.queue([{ op: "clip.remove", args: { id: "ghost" } }]);
    const result = await sync.resync();

    // Retrying forever would be worse: the state it assumed is gone. The count
    // is surfaced so the UI can say so rather than losing work silently.
    expect(result.dropped).toBe(1);
    expect(sync.pendingCount()).toBe(0);
  });

  it("ignores its own edit arriving back over the stream", async () => {
    let emit: ((e: StudioServerEvent) => void) | undefined;
    const { sync } = newSync(state, (fn) => {
      emit = fn;
    });
    await sync.open("song-1");

    sync.edit([renameOp("Mine")], { label: "Rename" });
    await sync.flush();

    emit?.({
      type: "op_applied",
      version: 99,
      ops: [renameOp("Mine")],
      origin: "me",
      at: "",
    });

    // Applying it again would double-apply an edit already reflected locally.
    expect(sync.doc.value?.name).toBe("Mine");
    expect(sync.version.value).not.toBe(99);
  });

  it("applies another client's edit from the stream", async () => {
    let emit: ((e: StudioServerEvent) => void) | undefined;
    const { sync } = newSync(state, (fn) => {
      emit = fn;
    });
    await sync.open("song-1");

    emit?.({
      type: "op_applied",
      version: 2,
      ops: [renameOp("From elsewhere")],
      origin: "other-client",
      at: "",
    });

    expect(sync.doc.value?.name).toBe("From elsewhere");
    expect(sync.version.value).toBe(2);
  });

  it("resyncs rather than interleaving when a remote edit lands mid-edit", async () => {
    let emit: ((e: StudioServerEvent) => void) | undefined;
    const { sync } = newSync(state, (fn) => {
      emit = fn;
    });
    await sync.open("song-1");

    sync.edit([renameOp("Local")], { label: "Rename" });
    state.serverDoc = song("Server truth");
    state.serverVersion = 5;

    emit?.({
      type: "op_applied",
      version: 5,
      ops: [renameOp("Server truth")],
      origin: "other-client",
      at: "",
    });

    // Two histories against different bases cannot be interleaved by guessing:
    // the client refetches and replays its own unacknowledged edit on top,
    // rather than applying the remote batch inline.
    await vi.waitFor(() => expect(sync.doc.value?.name).toBe("Local"));
    expect(sync.version.value).toBeGreaterThanOrEqual(5);
  });

  it("marks the session offline when the stream drops", async () => {
    const history = createStudioHistory();
    const api = makeApi(state) as unknown as {
      stream: ReturnType<typeof vi.fn>;
    };
    api.stream.mockImplementation(
      (_id: string, _on: unknown, onError: () => void) => {
        onError();
        return () => {};
      },
    );

    const sync = createStudioSync({
      history,
      api: api as never,
      debounceMs: 0,
      origin: "me",
    });
    await sync.open("song-1");

    // The document is still usable; it is simply no longer live.
    expect(sync.state.value).toBe("offline");
    expect(sync.doc.value).not.toBeNull();
  });

  it("refuses an edit the reducer rejects without changing the document", async () => {
    const { sync } = newSync(state);
    await sync.open("song-1");

    expect(() =>
      sync.edit([{ op: "clip.remove", args: { id: "nope" } }], {
        label: "Bad",
      }),
    ).toThrow();

    expect(sync.doc.value?.name).toBe("Fixture");
    expect(sync.pendingCount()).toBe(0);
  });
});
