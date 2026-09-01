import { describe, expect, it } from "vitest";
import {
  defaultSupertonicTtsSettings,
  normalizeSettings,
  normalizeStreamChunking,
} from "@/lib/tts/supertonic/settings";

describe("supertonic settings", () => {
  it("keeps only the session state the client still owns", () => {
    const settings = normalizeSettings({
      defaultEnabled: true,
      sessionEnabled: { a: true, b: false },
    });

    expect(settings).toEqual({
      defaultEnabled: true,
      streamChunking: "sentence",
      sessionEnabled: { a: true, b: false },
    });
  });

  // Payloads written before speech settings moved server-side carry voice,
  // language, steps, speed and imported Voice Builder styles. Those are the
  // server's now, so they are dropped rather than migrated — keeping them would
  // let a stale browser contradict the operator's config.
  it("drops synthesis parameters left in storage by older builds", () => {
    const settings = normalizeSettings({
      voiceId: "F2",
      language: "ko",
      totalSteps: 8,
      speed: 1.2,
      customVoices: [{ id: "custom_1", name: "mine", style: {} }],
      sessionEnabled: { a: true },
    } as never);

    expect(settings).toEqual({
      defaultEnabled: false,
      streamChunking: "sentence",
      sessionEnabled: { a: true },
    });
  });

  it("falls back to the default shape for unusable input", () => {
    expect(normalizeSettings(null)).toEqual(defaultSupertonicTtsSettings());
    expect(normalizeSettings({ sessionEnabled: "nope" } as never)).toEqual(
      defaultSupertonicTtsSettings(),
    );
  });
});

describe("stream chunking", () => {
  // An unrecognized mode must not hold speech back: sentence chunking is the
  // behavior every backend supports.
  it("falls back to sentence chunking for anything unrecognized", () => {
    expect(normalizeStreamChunking("message")).toBe("message");
    expect(normalizeStreamChunking("sentence")).toBe("sentence");
    expect(normalizeStreamChunking(undefined)).toBe("sentence");
    expect(normalizeStreamChunking("paragraph")).toBe("sentence");
  });
});
