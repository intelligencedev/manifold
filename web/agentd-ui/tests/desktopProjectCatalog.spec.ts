import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  connectDesktopProjectCatalog,
  desktopProjectMountedEvent,
} from "@/lib/desktopProjectCatalog";
import { emitNative, nativeListeners, resetNative } from "./support/native";

beforeEach(() => resetNative("desktop"));

describe("desktop project catalog", () => {
  it("registers native mount events in the application-wide catalog", () => {
    const register = vi.fn();
    const setCurrent = vi.fn(async () => {});
    const mounted = {
      id: "project-1",
      name: "Code",
      createdAt: "2026-07-21T00:00:00Z",
      updatedAt: "2026-07-21T00:00:00Z",
      sizeBytes: 0,
      files: 0,
      mounted: true,
    };

    const stop = connectDesktopProjectCatalog({ register, setCurrent });
    emitNative(desktopProjectMountedEvent, mounted);
    emitNative(desktopProjectMountedEvent, { id: "" });

    expect(register).toHaveBeenCalledOnce();
    expect(register).toHaveBeenCalledWith(mounted);
    expect(setCurrent).toHaveBeenCalledWith("project-1");
    stop();
    expect(nativeListeners(desktopProjectMountedEvent)).toBe(0);
  });
});
