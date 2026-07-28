import { fireEvent, render, waitFor } from "@testing-library/vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ProjectsView from "@/views/ProjectsView.vue";

const apiMocks = vi.hoisted(() => ({
  fetchProjectFileText: vi.fn(async (_id: string, path: string) =>
    path === "README.md"
      ? "# Diagram\n\n```mermaid\ngraph TD\n  A-->B\n```"
      : "",
  ),
  projectFileUrl: vi.fn(
    (id: string, path: string) =>
      `/api/projects/${encodeURIComponent(id)}/files?path=${encodeURIComponent(path)}`,
  ),
}));

const mermaidMocks = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn(async () => ({
    svg: '<svg viewBox="0 0 100 50"><g>diagram</g><script>bad()</script></svg>',
  })),
}));

vi.mock("@/api/client", () => ({
  listProjects: async () => [
    {
      id: "proj-1",
      name: "codeqa",
      createdAt: "2026-02-12T12:00:00Z",
      updatedAt: "2026-02-12T12:00:00Z",
      sizeBytes: 44100,
      files: 5,
    },
  ],
  createProject: async (name: string) => ({
    id: "proj-2",
    name,
    createdAt: "2026-02-13T12:00:00Z",
    updatedAt: "2026-02-13T12:00:00Z",
    sizeBytes: 0,
    files: 0,
  }),
  listProjectTree: async (_id: string, path = ".") => {
    if (!path || path === ".") {
      return [
        {
          name: "src",
          path: "src",
          isDir: true,
          sizeBytes: 0,
          modTime: "2026-02-13T12:00:00Z",
        },
        {
          name: "README.md",
          path: "README.md",
          isDir: false,
          sizeBytes: 56,
          modTime: "2026-02-13T12:00:00Z",
        },
      ];
    }
    return [];
  },
  deletePath: async () => {},
  createDir: async () => {},
  moveProjectPath: async () => {},
  fetchProjectFileText: apiMocks.fetchProjectFileText,
  saveProjectFileText: async () => {},
  setActiveProject: async () => {},
  getUserPreferences: async () => ({ activeProjectId: "proj-1" }),
  projectFileUrl: apiMocks.projectFileUrl,
}));

vi.mock("mermaid", () => ({
  default: mermaidMocks,
}));

describe("ProjectsView", () => {
  beforeEach(() => {
    document.documentElement.dataset.host = "web";
    apiMocks.fetchProjectFileText.mockClear();
    apiMocks.projectFileUrl.mockClear();
    mermaidMocks.initialize.mockClear();
    mermaidMocks.render.mockClear();
  });

  afterEach(() => {
    document.documentElement.removeAttribute("data-host");
    delete (window as Window & { runtime?: unknown }).runtime;
    delete (window as Window & { go?: unknown }).go;
  });

  it("renders mermaid fences in markdown preview", async () => {
    const { findByText, findByRole, container } = render(ProjectsView);

    await fireEvent.click(await findByText("README.md"));
    await fireEvent.click(
      await findByRole("button", {
        name: "Markdown",
      }),
    );

    await waitFor(() => {
      expect(mermaidMocks.initialize).toHaveBeenCalledWith(
        expect.objectContaining({
          securityLevel: "strict",
          startOnLoad: false,
          theme: "base",
          htmlLabels: false,
          themeVariables: expect.objectContaining({
            nodeTextColor: expect.any(String),
            primaryTextColor: expect.any(String),
            textColor: expect.any(String),
          }),
        }),
      );
      expect(mermaidMocks.render).toHaveBeenCalledWith(
        expect.stringMatching(/^project-mermaid-/),
        expect.stringContaining("graph TD"),
      );
    });

    await waitFor(() => {
      expect(container.querySelector(".md-mermaid-rendered svg")).toBeTruthy();
    });
    expect(container.querySelector(".md-mermaid-rendered script")).toBeNull();
  });

  it("mounts a dropped desktop folder and selects it immediately", async () => {
    document.documentElement.dataset.host = "desktop";
    const droppedProject = {
      id: "project-drop",
      name: "Dropped code",
      createdAt: "2026-07-22T00:00:00Z",
      updatedAt: "2026-07-22T00:00:00Z",
      sizeBytes: 0,
      files: 0,
      mounted: true,
    };
    let drop: ((x: number, y: number, paths: string[]) => void) | undefined;
    const onFileDropOff = vi.fn();
    (window as Window & { runtime?: unknown }).runtime = {
      OnFileDrop: (
        callback: (x: number, y: number, paths: string[]) => void,
        useDropTarget: boolean,
      ) => {
        expect(useDropTarget).toBe(true);
        drop = callback;
      },
      OnFileDropOff: onFileDropOff,
    };
    const mountDroppedProject = vi.fn().mockResolvedValue(droppedProject);
    (window as Window & { go?: unknown }).go = {
      desktop: {
        ProjectMounts: {
          SelectAndMountProject: vi.fn(),
          MountDroppedProject: mountDroppedProject,
          UnmountProject: vi.fn(),
        },
      },
    };

    const view = render(ProjectsView);
    await view.findByText("codeqa");
    expect(
      view.container.querySelector(".project-folder-drop-target"),
    ).toBeTruthy();
    drop?.(100, 100, ["/Users/me/dropped-code"]);

    await waitFor(() => {
      expect(mountDroppedProject).toHaveBeenCalledWith(
        "/Users/me/dropped-code",
      );
      expect(view.getByText("Dropped code")).toBeTruthy();
    });
    view.unmount();
    expect(onFileDropOff).toHaveBeenCalledOnce();
  });
});
