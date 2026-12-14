import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  connectNativeProjectFolderDrop,
  projectDropEvent,
  selectAndMountNativeProject,
  unmountNativeProject,
} from "@/lib/nativeProjectMounts";
import {
  ProjectMounts,
  emitNative,
  nativeListeners,
  onNativeEvent,
  resetNative,
} from "./support/native";

const project = {
  id: "project-1",
  name: "Code",
  createdAt: "2026-07-21T00:00:00Z",
  updatedAt: "2026-07-21T00:00:00Z",
  sizeBytes: 0,
  files: 0,
  mounted: true,
};

beforeEach(() => resetNative("desktop"));

describe("native project mounts", () => {
  it("is unavailable in the web host", async () => {
    resetNative("web");
    await expect(selectAndMountNativeProject()).resolves.toBeNull();
    await expect(unmountNativeProject("project-1", "Code")).rejects.toThrow(
      "Native project controls are unavailable",
    );
    connectNativeProjectFolderDrop({
      mounted: vi.fn(),
      failed: vi.fn(),
      pending: vi.fn(),
    })();
    expect(onNativeEvent).not.toHaveBeenCalled();
  });

  it("uses the native directory picker in desktop", async () => {
    ProjectMounts.SelectAndMountProject.mockResolvedValue(project);
    await expect(selectAndMountNativeProject()).resolves.toEqual(project);
  });

  it("uses the native confirmation and unmount bridge in desktop", async () => {
    ProjectMounts.UnmountProject.mockResolvedValue(true);

    await expect(unmountNativeProject("project-1", "Code")).resolves.toBe(true);
    expect(ProjectMounts.UnmountProject).toHaveBeenCalledWith(
      "project-1",
      "Code",
    );
  });

  it("reports a dropped folder's progress, result and refusal", () => {
    const reports: unknown[] = [];
    const disconnect = connectNativeProjectFolderDrop({
      mounted: (value) => void reports.push(["mounted", value]),
      failed: (message) => void reports.push(["failed", message]),
      pending: (value) => void reports.push(["pending", value]),
    });

    emitNative(projectDropEvent, { pending: true });
    emitNative(projectDropEvent, { pending: true, error: "Wait." });
    emitNative(projectDropEvent, { pending: false, project });
    emitNative(projectDropEvent, { pending: false, error: "Drop one folder." });

    expect(reports).toEqual([
      ["pending", true],
      ["pending", true],
      ["failed", "Wait."],
      ["pending", false],
      ["mounted", project],
      ["pending", false],
      ["failed", "Drop one folder."],
    ]);
    disconnect();
    expect(nativeListeners(projectDropEvent)).toBe(0);
  });
});
