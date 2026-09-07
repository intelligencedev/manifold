import { describe, expect, it } from "vitest";

import {
  FakeMidiSource,
  MidiRouter,
  WebMidiSource,
  CC_ALL_NOTES_OFF,
  type RoutedNote,
} from "@/lib/studio/midi";

function harness() {
  const routed: RoutedNote[] = [];
  const router = new MidiRouter((note) => routed.push(note));
  const source = new FakeMidiSource();
  router.attach(source);
  router.setTarget({ armedNodeId: "synth" });
  return { router, source, routed };
}

describe("routing live input", () => {
  it("sends messages to the armed instrument", () => {
    const { source, routed } = harness();
    source.deliver({ type: "note_on", channel: 0, note: 60, velocity: 90 });

    expect(routed).toHaveLength(1);
    expect(routed[0].nodeId).toBe("synth");
    expect(routed[0].message).toMatchObject({ note: 60 });
  });

  it("drops everything when nothing is armed", () => {
    const routed: RoutedNote[] = [];
    const router = new MidiRouter((note) => routed.push(note));
    const source = new FakeMidiSource();
    router.attach(source);

    source.deliver({ type: "note_on", channel: 0, note: 60, velocity: 90 });
    expect(routed).toEqual([]);
  });

  it("keeps the source's timestamp", () => {
    const { source, routed } = harness();
    source.deliver(
      { type: "note_on", channel: 0, note: 60, velocity: 90 },
      1234,
    );
    // Timestamped at the driver, not when the main thread noticed: the gap is
    // tens of milliseconds under load, and a fast passage would arrive in
    // clumps.
    expect(routed[0].time).toBe(1234);
  });

  it("ignores a muted port", () => {
    const { router, source, routed } = harness();
    router.setTarget({
      armedNodeId: "synth",
      mutedPorts: new Set(["fake"]),
    });
    source.deliver({ type: "note_on", channel: 0, note: 60, velocity: 90 });
    expect(routed).toEqual([]);
  });

  it("filters by channel when asked", () => {
    const { router, source, routed } = harness();
    router.setTarget({ armedNodeId: "synth", channelFilter: 2 });

    source.deliver({ type: "note_on", channel: 0, note: 60, velocity: 90 });
    source.deliver({ type: "note_on", channel: 2, note: 64, velocity: 90 });

    expect(routed).toHaveLength(1);
    expect(routed[0].message).toMatchObject({ note: 64 });
  });

  it("passes system realtime through, which has no channel", () => {
    const { router, source, routed } = harness();
    router.setTarget({ armedNodeId: "synth", channelFilter: 5 });
    source.deliver({ type: "clock" });
    // Filtering it out because it has no channel would break transport sync.
    expect(routed).toHaveLength(1);
  });
});

describe("releasing notes", () => {
  it("releases what is sounding when the armed track changes", () => {
    const { router, source, routed } = harness();
    source.deliver({ type: "note_on", channel: 0, note: 60, velocity: 90 });
    source.deliver({ type: "note_on", channel: 0, note: 64, velocity: 90 });
    routed.length = 0;

    router.setTarget({ armedNodeId: "other" });

    // Released on the instrument that was playing them. Sending the note-offs
    // to the new target would silence notes it never played and leave the old
    // one ringing.
    expect(routed).toHaveLength(2);
    expect(routed.every((note) => note.nodeId === "synth")).toBe(true);
    expect(routed.map((note) => note.message.type)).toEqual([
      "note_off",
      "note_off",
    ]);
  });

  it("does not release anything when the target is unchanged", () => {
    const { router, source, routed } = harness();
    source.deliver({ type: "note_on", channel: 0, note: 60, velocity: 90 });
    routed.length = 0;

    router.setTarget({ armedNodeId: "synth", channelFilter: 1 });
    expect(routed).toEqual([]);
  });

  it("forgets a note once it is released", () => {
    const { router, source } = harness();
    source.deliver({ type: "note_on", channel: 0, note: 60, velocity: 90 });
    source.deliver({ type: "note_off", channel: 0, note: 60, velocity: 0 });

    expect(router.soundingNotes("synth")).toEqual([]);
  });

  it("tracks several notes at once", () => {
    const { router, source } = harness();
    for (const note of [60, 64, 67]) {
      source.deliver({ type: "note_on", channel: 0, note, velocity: 90 });
    }
    expect(router.soundingNotes("synth")).toEqual([60, 64, 67]);
  });

  it("clears its own bookkeeping on all-notes-off", () => {
    const { router, source, routed } = harness();
    source.deliver({ type: "note_on", channel: 0, note: 60, velocity: 90 });
    routed.length = 0;

    source.deliver({
      type: "control_change",
      channel: 0,
      controller: CC_ALL_NOTES_OFF,
      value: 0,
    });

    // The instrument has already dropped them; going on believing they sound
    // would leave the router unable to release anything later.
    expect(router.soundingNotes("synth")).toEqual([]);
    // And the message still reaches the instrument.
    expect(routed.at(-1)!.message.type).toBe("control_change");
  });

  it("stops delivering once a source is detached", () => {
    const { router, source, routed } = harness();
    router.detach(source);
    source.deliver({ type: "note_on", channel: 0, note: 60, velocity: 90 });
    expect(routed).toEqual([]);
  });

  it("attaches a source only once", () => {
    const { router, source, routed } = harness();
    router.attach(source);
    source.deliver({ type: "note_on", channel: 0, note: 60, velocity: 90 });
    // Attaching twice would double every note, which sounds like a stuck key.
    expect(routed).toHaveLength(1);
  });
});

describe("Web MIDI", () => {
  it("reports unavailable rather than throwing where there is no Web MIDI", async () => {
    // WKWebView, measured in Phase 0. The desktop app takes the native bridge
    // instead, and nothing downstream knows which source is running.
    const source = new WebMidiSource({ request: undefined });
    expect(await source.open()).toBe(false);
  });

  it("reports unavailable when permission is refused", async () => {
    const source = new WebMidiSource({
      request: () => Promise.reject(new Error("denied")),
    });
    // The caller's response is to use another source, not to handle an
    // exception.
    expect(await source.open()).toBe(false);
  });

  it("lists ports and delivers their messages", async () => {
    const handlers: Record<string, (event: unknown) => void> = {};
    const port = {
      id: "p1",
      name: "Keystation",
      state: "connected",
      set onmidimessage(fn: ((event: unknown) => void) | null) {
        if (fn) handlers.p1 = fn;
      },
      get onmidimessage() {
        return handlers.p1 ?? null;
      },
    };

    const source = new WebMidiSource({
      request: async () => ({
        inputs: new Map([["p1", port]]),
        onstatechange: null,
      }),
    });

    expect(await source.open()).toBe(true);
    expect(source.ports()).toEqual([
      { id: "p1", name: "Keystation", connected: true },
    ]);

    const seen: unknown[] = [];
    source.subscribe((event) => seen.push(event.message));
    handlers.p1({ data: new Uint8Array([0x90, 60, 100]), timeStamp: 42 });

    expect(seen).toEqual([
      { type: "note_on", channel: 0, note: 60, velocity: 100 },
    ]);
  });
});
