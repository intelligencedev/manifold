import { afterEach, describe, expect, it, vi } from "vitest";

import {
  connectNativeProjectFolderDrop,
  nativeProjectMountsBinding,
  selectAndMountNativeProject,
  unmountNativeProject,
} from "@/lib/nativeProjectMounts";

describe("native project mounts", () => {
  afterEach(() => {
    delete document.documentElement.dataset.host;
  });

  it("is unavailable in the web host", async () => {
    document.documentElement.dataset.host = "web";
    const binding = {
      SelectAndMountProject: vi.fn(),
      MountDroppedProject: vi.fn(),
      UnmountProject: vi.fn(),
    };
    const candidate = { go: { desktop: { ProjectMounts: binding } } };
    expect(nativeProjectMountsBinding(candidate)).toBeUndefined();
    await expect(selectAndMountNativeProject(candidate)).resolves.toBeNull();
    await expect(
      unmountNativeProject("project-1", "Code", candidate),
    ).rejects.toThrow("Native project controls are unavailable");
  });

  it("uses the native directory picker in desktop", async () => {
    document.documentElement.dataset.host = "desktop";
    const mountedProject = {
      id: "project-1",
      name: "Code",
      createdAt: "2026-07-21T00:00:00Z",
      updatedAt: "2026-07-21T00:00:00Z",
      sizeBytes: 0,
      files: 0,
      mounted: true,
    };
    const binding = {
      SelectAndMountProject: vi.fn().mockResolvedValue(mountedProject),
      MountDroppedProject: vi.fn(),
      UnmountProject: vi.fn(),
    };
    const candidate = { go: { desktop: { ProjectMounts: binding } } };
    await expect(selectAndMountNativeProject(candidate)).resolves.toEqual(
      mountedProject,
    );
  });

  it("uses the native confirmation and unmount bridge in desktop", async () => {
    document.documentElement.dataset.host = "desktop";
    const binding = {
      SelectAndMountProject: vi.fn(),
      MountDroppedProject: vi.fn(),
      UnmountProject: vi.fn().mockResolvedValue(true),
    };
    const candidate = { go: { desktop: { ProjectMounts: binding } } };

    await expect(
      unmountNativeProject("project-1", "Code", candidate),
    ).resolves.toBe(true);
    expect(binding.UnmountProject).toHaveBeenCalledWith("project-1", "Code");
  });

  it("mounts one native folder drop and reports progress", async () => {
    document.documentElement.dataset.host = "desktop";
    const mountedProject = {
      id: "project-drop",
      name: "Dropped code",
      createdAt: "2026-07-22T00:00:00Z",
      updatedAt: "2026-07-22T00:00:00Z",
      sizeBytes: 0,
      files: 0,
      mounted: true,
    };
    const binding = {
      SelectAndMountProject: vi.fn(),
      MountDroppedProject: vi.fn().mockResolvedValue(mountedProject),
      UnmountProject: vi.fn(),
    };
    const candidate = { go: { desktop: { ProjectMounts: binding } } };
    let drop: ((x: number, y: number, paths: string[]) => void) | undefined;
    const runtime = {
      OnFileDrop: vi.fn(
        (
          callback: (x: number, y: number, paths: string[]) => void,
          useDropTarget: boolean,
        ) => {
          expect(useDropTarget).toBe(true);
          drop = callback;
        },
      ),
      OnFileDropOff: vi.fn(),
    };
    const mounted = vi.fn();
    const failed = vi.fn();
    const pending = vi.fn();

    const disconnect = connectNativeProjectFolderDrop({
      host: "desktop",
      runtime,
      candidate,
      mounted,
      failed,
      pending,
    });
    drop?.(20, 30, ["/Users/me/code"]);
    await vi.waitFor(() =>
      expect(mounted).toHaveBeenCalledWith(mountedProject),
    );

    expect(binding.MountDroppedProject).toHaveBeenCalledWith("/Users/me/code");
    expect(pending).toHaveBeenNthCalledWith(1, true);
    expect(pending).toHaveBeenLastCalledWith(false);
    expect(failed).not.toHaveBeenCalled();
    disconnect();
    expect(runtime.OnFileDropOff).toHaveBeenCalledOnce();
  });

  it("rejects multi-item drops before they reach the native mount binding", () => {
    document.documentElement.dataset.host = "desktop";
    const binding = {
      SelectAndMountProject: vi.fn(),
      MountDroppedProject: vi.fn(),
      UnmountProject: vi.fn(),
    };
    const candidate = { go: { desktop: { ProjectMounts: binding } } };
    let drop: ((x: number, y: number, paths: string[]) => void) | undefined;
    const runtime = {
      OnFileDrop: vi.fn(
        (callback: (x: number, y: number, paths: string[]) => void) => {
          drop = callback;
        },
      ),
      OnFileDropOff: vi.fn(),
    };
    const failed = vi.fn();

    connectNativeProjectFolderDrop({
      host: "desktop",
      runtime,
      candidate,
      mounted: vi.fn(),
      failed,
    });
    drop?.(0, 0, ["/one", "/two"]);

    expect(binding.MountDroppedProject).not.toHaveBeenCalled();
    expect(failed).toHaveBeenCalledWith(
      expect.objectContaining({ message: "Drop one folder at a time." }),
    );
  });
});
