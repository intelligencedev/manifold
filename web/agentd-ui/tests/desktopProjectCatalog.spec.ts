import { describe, expect, it, vi } from "vitest";

import {
  connectDesktopProjectCatalog,
  desktopProjectMountedEvent,
} from "@/lib/desktopProjectCatalog";

describe("desktop project catalog", () => {
  it("registers native mount events in the application-wide catalog", () => {
    let listener: ((...data: unknown[]) => void) | undefined;
    const disconnect = vi.fn();
    const runtime = {
      EventsOn: vi.fn(
        (event: string, callback: (...data: unknown[]) => void) => {
          expect(event).toBe(desktopProjectMountedEvent);
          listener = callback;
          return disconnect;
        },
      ),
    };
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

    const stop = connectDesktopProjectCatalog({
      host: "desktop",
      runtime,
      register,
      setCurrent,
    });
    listener?.(mounted);

    expect(register).toHaveBeenCalledWith(mounted);
    expect(setCurrent).toHaveBeenCalledWith("project-1");
    stop();
    expect(disconnect).toHaveBeenCalledOnce();
  });
});
