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

    // The server has not committed yet, so this refetch returns a document
    // without the rename. The in-flight batch is what puts it back.
    await sync.resync();
    expect(sync.doc.value!.name).toBe("Renamed");

    release();
    await flushing;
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
    await sync.flush();

    // Losing these would leave the client showing an edit the server never got.
    expect(sync.pendingCount()).toBe(1);
    expect(sync.state.value).toBe("error");
    expect(sync.lastError.value).toContain("network down");
    expect(sync.doc.value?.name).toBe("A");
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
