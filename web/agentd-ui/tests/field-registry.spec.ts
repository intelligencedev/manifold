import { describe, expect, it } from "vitest";

import {
  channelOverlaps,
  fieldRegistry,
  focusedFieldKeys,
  patchFieldKeys,
} from "@/config/fieldRegistry";

describe("fieldRegistry", () => {
  it("registers every field with a canonical path and a write channel", () => {
    expect(fieldRegistry.length).toBeGreaterThan(0);
    for (const field of fieldRegistry) {
      expect(field.key).toBeTruthy();
      expect(field.configPath).toMatch(/^agentdSettings(\.serverConfig)?\./);
      expect(["focused", "patch"]).toContain(field.channel);
      expect(field.section).toBeTruthy();
    }
  });

  it("assigns each key to exactly one write channel", () => {
    // This is the invariant that prevents re-introducing two editors for the
    // same value: PKs must live on the live-apply (focused) channel ONLY, and
    // nested serverConfig groups on the patch (disk-only) channel ONLY.
    expect(channelOverlaps()).toEqual([]);
  });

  it("keeps the credential keys on the live-apply channel", () => {
    const focused = new Set(focusedFieldKeys());
    for (const key of ["llmApiKey", "embedApiKey", "rerankApiKey"]) {
      expect(focused.has(key)).toBe(true);
    }
  });

  it("keeps channels non-empty and mutually exclusive in aggregate", () => {
    const focused = new Set(focusedFieldKeys());
    const patch = new Set(patchFieldKeys());
    expect(focused.size).toBeGreaterThan(0);
    expect(patch.size).toBeGreaterThan(0);
    const shared = [...focused].filter((key) => patch.has(key));
    expect(shared).toEqual([]);
  });
});
